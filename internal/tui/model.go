package tui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"opencode-dashboard/internal/quota"
	"opencode-dashboard/internal/source"
	"opencode-dashboard/internal/stats"
)

const (
	// autoRefreshInterval is how often usage and quotas reload on their own.
	autoRefreshInterval = 60 * time.Second
	// Poll faster only while the first indexes are being published.
	clockInterval = 10 * time.Second
	indexInterval = time.Second

	sessionsPageSizeMin = 10
	sessionsPageSizeMax = 50

	// webHint is shown when a key asks for a drill-down the TUI leaves to the
	// web dashboard on purpose.
	webHint = "Drill-downs live in the web dashboard — run: opencode-dashboard web"
)

type dailyMetric string

const (
	dailyMetricCost     dailyMetric = "cost"
	dailyMetricSessions dailyMetric = "sessions"
	dailyMetricMessages dailyMetric = "messages"
	dailyMetricRequests dailyMetric = "requests"
	dailyMetricTokens   dailyMetric = "tokens"
)

// dashboardData holds the loaded data for the single global period. Switching
// source or period resets this wholesale and refetches (no per-period caching).
type dashboardData struct {
	Daily    stats.DailyStats
	Models   stats.ModelStats
	Tools    stats.ToolStats
	Projects stats.ProjectStats
	Sessions stats.SessionList
	// AllOverview is the cross-source aggregate that powers the Overview tab. It
	// is loaded independently of the per-source snapshot (it spans every source)
	// and survives source switches.
	AllOverview source.AllSourcesOverview
}

// Every load carries the sequence number it was started with, so a slow
// response for a source or period the user has already left is discarded
// instead of overwriting what is on screen.
type snapshotLoadedMsg struct {
	seq         int
	sessionsSeq int
	data        dashboardData
	loadedAt    time.Time
	err         error
}

type aggregateLoadedMsg struct {
	seq      int
	all      source.AllSourcesOverview
	loadedAt time.Time
	err      error
}

type sessionsLoadedMsg struct {
	seq  int
	list stats.SessionList
	err  error
}

type quotasLoadedMsg struct {
	resp quota.Response
}

// autoRefreshTickMsg fires every autoRefreshInterval. gen ties a tick to the
// toggle state that scheduled it, so switching auto-refresh off and on again
// never leaves two tick chains running.
type autoRefreshTickMsg struct{ gen int }

// clockTickMsg refreshes relative labels and observes index transitions.
type clockTickMsg struct{}

type model struct {
	registry       *source.Registry
	selectedSource source.SourceID
	src            source.Source     // resolved active source (nil if unavailable)
	srcInfo        source.SourceInfo // cached Info() for the status bar
	srcErr         error
	opts           Options
	index          IndexProgress
	now            func() time.Time

	styles styles
	keys   keyMap

	width  int
	height int
	sized  bool // a real terminal size has arrived

	activeTab    tabID
	helpVisible  bool
	notice       string            // one-shot footer message, cleared by the next key
	period       stats.PeriodQuery // GLOBAL time range applied to every tab
	dailyMetric  dailyMetric
	dailyCursor  int // selected bucket; negative follows the latest
	periodPicker periodPickerOverlayState
	sourcePicker sourcePickerOverlayState
	filterMode   bool

	// Per-source snapshot (Daily, Projects, Tools, Models, Sessions).
	loading         bool
	loaded          bool
	loadErr         error
	loadSeq         int
	sessionsLoading bool
	sessionsSeq     int
	lastLoaded      time.Time

	// Cross-source aggregate (Overview).
	aggLoading bool
	aggLoaded  bool
	aggErr     error
	aggSeq     int

	data     dashboardData
	models   modelTableState
	tools    toolTableState
	projects projectTableState
	sessions sessionTableState
	quotas   quotaState

	autoRefresh bool
	autoGen     int
}

func newModel(reg *source.Registry, startup source.SourceID, opts Options) *model {
	m := &model{
		registry:       reg,
		selectedSource: startup,
		opts:           opts,
		now:            time.Now,
		styles:         newStyles(),
		keys:           defaultKeyMap(),
		width:          120,
		height:         36,
		activeTab:      tabOverview,
		period:         stats.PeriodQuery{Period: stats.DefaultPeriodPreset},
		dailyMetric:    dailyMetricCost,
		dailyCursor:    -1,
		models:         modelTableState{sort: modelSortCost},
		tools:          toolTableState{sort: toolSortRuns},
		projects:       projectTableState{sort: projectSortCost},
		sessions:       sessionTableState{page: 1, sort: stats.SessionSortNewest},
		autoRefresh:    true,
	}
	m.readIndexProgress()
	m.resolveSource()
	return m
}

// Never count an incomplete aggregate as final once an index is published.
// Changes in the batch counters alone only require a redraw.
func (m *model) readIndexProgress() bool {
	if m.opts.IndexProgress == nil {
		return false
	}
	previous := m.index.Pending
	m.index = m.opts.IndexProgress()
	if slices.Equal(previous, m.index.Pending) {
		return false
	}
	m.aggLoaded = false
	m.aggErr = nil
	return true
}

func (m *model) waitingForIndex() bool {
	return slices.Contains(m.index.Pending, m.selectedSource)
}

// resolveSource resolves the selected source from the registry and caches its Info.
func (m *model) resolveSource() {
	if m.registry == nil {
		m.src, m.srcErr = nil, errors.New("source registry is not configured")
		return
	}
	src, err := m.registry.Resolve(string(m.selectedSource))
	m.src, m.srcErr = src, err
	if src != nil {
		m.srcInfo = src.Info(context.Background())
		return
	}
	// Source unavailable — keep its last-known Info for the status bar/picker.
	for _, info := range m.registry.List(context.Background()) {
		if info.ID == m.selectedSource {
			m.srcInfo = info
			return
		}
	}
}

// hasQuotas reports whether this session was given a quota service.
func (m *model) hasQuotas() bool { return m.opts.Quotas != nil }

// busy reports whether any load is in flight.
func (m *model) busy() bool {
	return m.loading || m.sessionsLoading || m.aggLoading || m.quotas.loading
}

// inputOpen reports whether a picker or the filter prompt owns the keyboard.
func (m *model) inputOpen() bool {
	return m.periodPicker.visible || m.sourcePicker.visible || m.filterMode
}

// typing reports whether printable keys are being entered as text.
func (m *model) typing() bool {
	return m.filterMode || (m.periodPicker.visible && m.periodPicker.mode == periodPickerCustom)
}

// loadAllForCurrent refetches every per-source tab for the active source and
// global period.
func (m *model) loadAllForCurrent() tea.Cmd {
	m.loadSeq++
	m.sessionsSeq++
	// The snapshot supersedes any outstanding page. Its stale reply will
	// be ignored and therefore cannot clear the page's busy flag later.
	m.sessionsLoading = false
	m.loading = !m.waitingForIndex()
	if !m.loading {
		m.loaded = false
		m.loadErr = nil
		return nil
	}
	if size := m.sessionsPageSize(); size != m.sessions.pageSize {
		// A different page size renumbers every page; start over at the top.
		m.sessions.pageSize = size
		m.sessions.page = 1
		m.sessions.cursor = 0
	}
	seq, sessionsSeq := m.loadSeq, m.sessionsSeq
	if m.src == nil {
		err := m.srcErr
		if err == nil {
			err = errSourceUnavailable
		}
		return func() tea.Msg { return snapshotLoadedMsg{seq: seq, sessionsSeq: sessionsSeq, err: err} }
	}
	return loadSnapshotCmd(m.src, m.period, m.currentSessionQuery(), seq, sessionsSeq)
}

// loadSessions refetches only the sessions page (pagination, sort, filter).
func (m *model) loadSessions() tea.Cmd {
	if m.waitingForIndex() {
		return nil
	}
	m.sessionsLoading = true
	m.sessionsSeq++
	return loadSessionsCmd(m.src, m.currentSessionQuery(), m.sessionsSeq)
}

func (m *model) loadAggregate() tea.Cmd {
	m.aggLoading = true
	m.aggSeq++
	return loadAggregateCmd(m.registry, m.period, m.aggSeq, m.index.Pending...)
}

// loadQuotas refetches provider quotas. They are independent of the source and
// the time range, so they load as their own command.
func (m *model) loadQuotas() tea.Cmd {
	if !m.hasQuotas() {
		return nil
	}
	m.quotas.loading = true
	return loadQuotasCmd(m.opts.Quotas)
}

// reloadAll refetches the per-source snapshot AND the cross-source aggregate for
// the current global period. The aggregate (Overview tab) is registry-wide and
// source-independent, so it runs concurrently with the per-source snapshot.
func (m *model) reloadAll() tea.Cmd {
	return tea.Batch(m.loadAllForCurrent(), m.loadAggregate())
}

// refresh re-reads the source preferences (a source toggled in the web
// dashboard takes effect here too) and reloads usage and quotas. Manual and
// automatic refreshes share it.
func (m *model) refresh() tea.Cmd {
	if m.registry != nil {
		revision := m.registry.Revision()
		_ = m.registry.RefreshPreferences(context.Background())
		if revision != m.registry.Revision() {
			m.data = dashboardData{}
			m.loaded = false
			m.aggLoaded = false
		}
		if !m.registry.Enabled(m.selectedSource) {
			for _, info := range m.registry.List(context.Background()) {
				if info.Enabled && info.Available {
					m.selectSource(info.ID)
					break
				}
			}
		}
	}
	m.readIndexProgress()
	m.resolveSource()
	return tea.Batch(m.reloadAll(), m.loadQuotas())
}

// tickAfter schedules a message; a variable so tests can observe ticks
// without waiting for them.
var tickAfter = tea.Tick

func autoRefreshTick(gen int) tea.Cmd {
	return tickAfter(autoRefreshInterval, func(time.Time) tea.Msg { return autoRefreshTickMsg{gen: gen} })
}

func (m *model) clockTick() tea.Cmd {
	interval := clockInterval
	if len(m.index.Pending) != 0 {
		interval = indexInterval
	}
	return tickAfter(interval, func(time.Time) tea.Msg { return clockTickMsg{} })
}

func (m *model) Init() tea.Cmd {
	return tea.Batch(m.reloadAll(), m.loadQuotas(), autoRefreshTick(m.autoGen), m.clockTick())
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		// The real size is kept even when it is below the minimum: render then
		// says so instead of drawing a frame the terminal would wrap.
		m.width = max(msg.Width, 1)
		m.height = max(msg.Height, 1)
		m.clampScroll()
		if !m.sized {
			// The first load was sized for the placeholder terminal; refetch
			// the sessions page once the real height is known.
			m.sized = true
			if size := m.sessionsPageSize(); size != m.sessions.pageSize && m.src != nil {
				m.sessions.pageSize = size
				m.sessions.page = 1
				m.sessions.cursor = 0
				return m, m.loadSessions()
			}
		}
		return m, nil

	case snapshotLoadedMsg:
		if msg.seq != m.loadSeq {
			return m, nil
		}
		m.loading = false
		if msg.err != nil {
			m.loadErr = msg.err
			return m, nil
		}
		m.loadErr = nil
		m.loaded = true
		m.lastLoaded = msg.loadedAt
		// Preserve what loads independently of this snapshot: the cross-source
		// aggregate, and a newer sessions page requested while it was in flight.
		agg, sessions := m.data.AllOverview, m.data.Sessions
		m.data = msg.data
		m.data.AllOverview = agg
		if msg.sessionsSeq == m.sessionsSeq {
			m.applyLoadedSessions(msg.data.Sessions)
		} else {
			m.data.Sessions = sessions
		}
		m.reconcileTableCursors()
		return m, nil

	case aggregateLoadedMsg:
		if msg.seq != m.aggSeq {
			return m, nil
		}
		m.aggLoading = false
		if msg.err != nil {
			m.aggErr = msg.err
			return m, nil
		}
		m.aggErr = nil
		m.aggLoaded = true
		m.data.AllOverview = msg.all
		return m, nil

	case sessionsLoadedMsg:
		if msg.seq != m.sessionsSeq {
			return m, nil
		}
		m.sessionsLoading = false
		if msg.err != nil {
			m.loadErr = msg.err
			return m, nil
		}
		m.loadErr = nil
		m.applyLoadedSessions(msg.list)
		return m, nil

	case quotasLoadedMsg:
		m.quotas.loading = false
		m.quotas.loaded = true
		m.quotas.resp = msg.resp
		m.clampScroll()
		return m, nil

	case autoRefreshTickMsg:
		if !m.autoRefresh || msg.gen != m.autoGen {
			return m, nil // a tick from before the last toggle
		}
		next := autoRefreshTick(m.autoGen)
		if m.busy() || m.inputOpen() {
			// Never stack a load on a load, or reshuffle rows under a prompt.
			return m, next
		}
		return m, tea.Batch(m.refresh(), next)

	case clockTickMsg:
		// Completing the initial load is independent of the auto-refresh
		// toggle. Resolve again to pick up the newly registered wrapper.
		if m.readIndexProgress() {
			m.resolveSource()
			return m, tea.Batch(m.reloadAll(), m.clockTick())
		}
		return m, m.clockTick()

	case tea.KeyPressMsg:
		return m.updateKey(msg)
	}

	return m, nil
}

func (m *model) updateKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := msg.String()

	// Ctrl+C always quits; a bare "q" is text while a prompt is being typed.
	if key == "ctrl+c" || (matches(key, m.keys.Quit...) && !m.typing()) {
		return m, tea.Quit
	}
	m.notice = ""

	if m.periodPicker.visible {
		return m.updatePeriodPickerKey(msg)
	}
	if m.sourcePicker.visible {
		return m.updateSourcePickerKey(msg)
	}
	if m.filterMode {
		return m.updateFilterKey(msg)
	}
	if m.helpVisible {
		if matches(key, m.keys.Close...) || matches(key, m.keys.Help...) {
			m.helpVisible = false
		}
		return m, nil
	}

	switch {
	case matches(key, m.keys.Help...):
		m.helpVisible = true
		return m, nil
	case matches(key, m.keys.Refresh...):
		return m, m.refresh()
	case matches(key, m.keys.AutoRefresh...):
		return m, m.toggleAutoRefresh()
	case matches(key, m.keys.Period...):
		m.openPeriodPicker()
		return m, nil
	case matches(key, m.keys.Source...):
		m.openSourcePicker()
		return m, nil
	case matches(key, m.keys.PrevTab...):
		m.activeTab = previousTab(m.activeTab)
		return m, nil
	case matches(key, m.keys.NextTab...):
		m.activeTab = nextTab(m.activeTab)
		return m, nil
	}
	if tab, ok := tabFromKey(key); ok {
		m.activeTab = tab
		return m, nil
	}

	switch m.activeTab {
	case tabDaily:
		return m.updateDailyKey(key)
	case tabProjects:
		return m.updateStaticTableKey(key, len(m.visibleProjectEntries()), &m.projects.filterState, func() {
			m.projects.sort = nextProjectSort(m.projects.sort)
		})
	case tabTools:
		return m.updateStaticTableKey(key, len(m.visibleToolEntries()), &m.tools.filterState, func() {
			m.tools.sort = nextToolSort(m.tools.sort)
		})
	case tabModels:
		return m.updateStaticTableKey(key, len(m.visibleModelEntries()), &m.models.filterState, func() {
			m.models.sort = nextModelSort(m.models.sort)
		})
	case tabSessions:
		return m.updateSessionsKey(key)
	case tabQuotas:
		return m.updateQuotasKey(key)
	default:
		return m, nil
	}
}

// toggleAutoRefresh flips the periodic refresh. Turning it on starts a fresh
// tick chain; the generation bump retires any tick still in flight.
func (m *model) toggleAutoRefresh() tea.Cmd {
	m.autoRefresh = !m.autoRefresh
	m.autoGen++
	if !m.autoRefresh {
		return nil
	}
	return autoRefreshTick(m.autoGen)
}

// moveCursor applies the shared up/down/top/bottom keys to a list cursor and
// reports whether the key was one of them.
func (m *model) moveCursor(key string, count int, cursor *int) bool {
	last := max(count-1, 0)
	switch {
	case matches(key, m.keys.Down...):
		*cursor = clamp(*cursor+1, 0, last)
	case matches(key, m.keys.Up...):
		*cursor = clamp(*cursor-1, 0, last)
	case matches(key, m.keys.Top...):
		*cursor = 0
	case matches(key, m.keys.Bottom...):
		*cursor = last
	default:
		return false
	}
	return true
}

// updateStaticTableKey handles the tables that filter and sort in memory
// (Projects, Tools, Models).
func (m *model) updateStaticTableKey(key string, count int, state *filterState, cycleSort func()) (tea.Model, tea.Cmd) {
	switch {
	case matches(key, m.keys.Filter...):
		m.filterMode = true
		state.filterDraft = state.filter
	case matches(key, m.keys.Sort...):
		cycleSort()
		state.cursor = 0
	case matches(key, m.keys.Select...):
		m.notice = webHint
	default:
		m.moveCursor(key, count, &state.cursor)
	}
	return m, nil
}

func (m *model) updateSessionsKey(key string) (tea.Model, tea.Cmd) {
	count := len(m.data.Sessions.Sessions)
	switch {
	case matches(key, m.keys.Filter...):
		m.filterMode = true
		m.sessions.filterDraft = m.sessions.filter
	case matches(key, m.keys.Sort...):
		m.sessions.sort = nextSessionSort(m.sessions.sort)
		m.sessions.page = 1
		m.sessions.cursor = 0
		return m, m.loadSessions()
	case matches(key, m.keys.NextPage...):
		if hasNextSessionPage(m.data.Sessions) {
			m.sessions.page++
			m.sessions.cursor = 0
			return m, m.loadSessions()
		}
	case matches(key, m.keys.PrevPage...):
		if m.sessions.page > 1 {
			m.sessions.page--
			m.sessions.cursor = 0
			return m, m.loadSessions()
		}
	case matches(key, m.keys.Select...):
		m.notice = webHint
	default:
		m.moveCursor(key, count, &m.sessions.cursor)
	}
	return m, nil
}

func (m *model) updateDailyKey(key string) (tea.Model, tea.Cmd) {
	count := len(m.data.Daily.Days)
	switch {
	case matches(key, m.keys.Metric...):
		m.dailyMetric = nextDailyMetric(m.dailyMetric)
	case matches(key, m.keys.Select...):
		m.notice = webHint
	case matches(key, m.keys.Bottom...):
		m.dailyCursor = -1 // back to following the latest bucket
	case count > 0:
		cursor := m.dailyCursor
		if cursor < 0 || cursor >= count {
			cursor = count - 1
		}
		if m.moveCursor(key, count, &cursor) {
			m.dailyCursor = cursor
		}
	}
	return m, nil
}

func (m *model) updateQuotasKey(key string) (tea.Model, tea.Cmd) {
	m.moveCursor(key, m.quotaScrollLimit()+1, &m.quotas.scroll)
	return m, nil
}

func (m *model) updateFilterKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	state := m.activeFilterState()
	if state == nil {
		m.filterMode = false
		return m, nil
	}
	switch {
	case matches(key, m.keys.Close...):
		m.filterMode = false
		state.filterDraft = ""
	case key == "enter":
		return m.applyActiveFilter(state)
	case key == "backspace" || key == "ctrl+h":
		state.filterDraft = trimTrailingRune(state.filterDraft)
	case len(msg.Text) > 0:
		state.filterDraft += msg.Text
	}
	return m, nil
}

// activeFilterState is the filter of the table in front, or nil on a tab
// without one.
func (m *model) activeFilterState() *filterState {
	switch m.activeTab {
	case tabModels:
		return &m.models.filterState
	case tabTools:
		return &m.tools.filterState
	case tabProjects:
		return &m.projects.filterState
	case tabSessions:
		return &m.sessions.filterState
	default:
		return nil
	}
}

func (m *model) applyActiveFilter(state *filterState) (tea.Model, tea.Cmd) {
	m.filterMode = false
	trimmed := strings.TrimSpace(oneLine(state.filterDraft))
	state.filterDraft = ""
	if trimmed == state.filter {
		return m, nil
	}
	state.filter = trimmed
	state.cursor = 0
	if m.activeTab == tabSessions {
		// Sessions filter server-side: the filter is part of the page query.
		m.sessions.page = 1
		return m, m.loadSessions()
	}
	m.reconcileTableCursors()
	return m, nil
}

func (m *model) currentSessionQuery() stats.SessionQuery {
	pageSize := m.sessions.pageSize
	if pageSize <= 0 {
		pageSize = sessionsPageSizeMin
	}
	return stats.SessionQuery{
		Page:     m.sessions.page,
		PageSize: pageSize,
		Filter:   m.sessions.filter,
		Sort:     m.sessions.sort,
		Period:   m.period.Period,
		From:     m.period.From,
		To:       m.period.To,
	}
}

func (m *model) applyLoadedSessions(list stats.SessionList) {
	m.data.Sessions = list
	if list.Page > 0 {
		m.sessions.page = list.Page
	}
	m.sessions.cursor = clamp(m.sessions.cursor, 0, max(len(list.Sessions)-1, 0))
}

func (m *model) reconcileTableCursors() {
	m.models.cursor = clamp(m.models.cursor, 0, max(len(m.visibleModelEntries())-1, 0))
	m.tools.cursor = clamp(m.tools.cursor, 0, max(len(m.visibleToolEntries())-1, 0))
	m.projects.cursor = clamp(m.projects.cursor, 0, max(len(m.visibleProjectEntries())-1, 0))
	if m.dailyCursor >= len(m.data.Daily.Days) {
		m.dailyCursor = -1
	}
}

// clampScroll keeps the Quotas tab scroll position valid after a resize or a
// new quota response.
func (m *model) clampScroll() {
	m.quotas.scroll = clamp(m.quotas.scroll, 0, m.quotaScrollLimit())
}

func (m *model) quotaScrollLimit() int {
	width, height := m.contentSize()
	return quotaScrollMax(m.styles, width, height, m.quotas, m.now())
}

// sessionsPageSize fits the sessions page to the rows the tab can show, so a
// tall terminal is filled and a short one is not paginated twice over.
func (m *model) sessionsPageSize() int {
	width, height := m.contentSize()
	// Budget for the fullest chrome (headline numbers and a cost legend), so a
	// page never needs scrolling just because the legend showed up.
	rows, _, _ := tableRowsBudget(width, height, tableTab{kpis: make([]kpi, 4), legend: "cost"})
	return clamp(rows, sessionsPageSizeMin, sessionsPageSizeMax)
}

var errSourceUnavailable = errors.New("selected source is unavailable")

// loadAggregateCmd computes the cross-source Overview aggregate for the period
// with source.AggregateOverview — the function behind GET /api/v1/overview/all.
// The outer timeout is a coarse safety bound; per-source fan-out and timeouts
// are handled inside it so partial results still come back.
func loadAggregateCmd(reg *source.Registry, pq stats.PeriodQuery, seq int, exclude ...source.SourceID) tea.Cmd {
	return func() tea.Msg {
		if reg == nil {
			return aggregateLoadedMsg{seq: seq, err: errors.New("source registry is not configured")}
		}
		// Outer bound > (per-call timeout × calls-per-source) so a heavy source's
		// sequential calls all fit; per-source fan-out runs concurrently.
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		all, err := source.AggregateOverview(ctx, reg, pq, source.AggregateOptions{
			ExcludeSources:   exclude,
			IncludeTrend:     true,
			TopN:             5,
			PerSourceTimeout: 10 * time.Second,
		})
		return aggregateLoadedMsg{seq: seq, all: all, loadedAt: time.Now(), err: err}
	}
}

// loadSnapshotCmd reads the per-source tabs through source.Source, the same
// interface the HTTP handlers call.
func loadSnapshotCmd(src source.Source, pq stats.PeriodQuery, query stats.SessionQuery, seq, sessionsSeq int) tea.Cmd {
	return func() tea.Msg {
		fail := func(err error) tea.Msg {
			return snapshotLoadedMsg{seq: seq, sessionsSeq: sessionsSeq, err: err}
		}
		if src == nil {
			return fail(errSourceUnavailable)
		}

		var data dashboardData
		var err error
		load := func(fn func(ctx context.Context) error) bool {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			err = fn(ctx)
			return err == nil
		}

		if !load(func(ctx context.Context) error { var e error; data.Daily, e = src.Daily(ctx, pq); return e }) {
			return fail(err)
		}
		if !load(func(ctx context.Context) error { var e error; data.Projects, e = src.Projects(ctx, pq); return e }) {
			return fail(err)
		}
		if !load(func(ctx context.Context) error { var e error; data.Tools, e = src.Tools(ctx, pq); return e }) {
			return fail(err)
		}
		if !load(func(ctx context.Context) error { var e error; data.Models, e = src.Models(ctx, pq); return e }) {
			return fail(err)
		}
		if !load(func(ctx context.Context) error { var e error; data.Sessions, e = src.Sessions(ctx, query); return e }) {
			return fail(err)
		}

		return snapshotLoadedMsg{seq: seq, sessionsSeq: sessionsSeq, data: data, loadedAt: time.Now()}
	}
}

func loadSessionsCmd(src source.Source, query stats.SessionQuery, seq int) tea.Cmd {
	return func() tea.Msg {
		if src == nil {
			return sessionsLoadedMsg{seq: seq, err: errSourceUnavailable}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		list, err := src.Sessions(ctx, query)
		return sessionsLoadedMsg{seq: seq, list: list, err: err}
	}
}

// loadQuotasCmd asks the quota service — the one behind GET /api/v1/quotas —
// for every provider's limits. Each provider is individually time-boxed inside
// the service; the outer bound only guards against a stuck call.
func loadQuotasCmd(provider QuotaProvider) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		return quotasLoadedMsg{resp: provider.Quotas(ctx)}
	}
}

func nextDailyMetric(current dailyMetric) dailyMetric {
	switch current {
	case dailyMetricCost:
		return dailyMetricSessions
	case dailyMetricSessions:
		return dailyMetricMessages
	case dailyMetricMessages:
		return dailyMetricRequests
	case dailyMetricRequests:
		return dailyMetricTokens
	default:
		return dailyMetricCost
	}
}

func hasNextSessionPage(list stats.SessionList) bool {
	if list.PageSize <= 0 {
		return false
	}
	return int64(list.Page*list.PageSize) < list.Total
}

func trimTrailingRune(value string) string {
	runes := []rune(value)
	if len(runes) == 0 {
		return value
	}
	return string(runes[:len(runes)-1])
}
