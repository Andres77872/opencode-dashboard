package tui

import (
	"errors"
	"path/filepath"
	"testing"

	tea "charm.land/bubbletea/v2"

	"opencode-dashboard/internal/pricingalias"
	"opencode-dashboard/internal/source"
	"opencode-dashboard/internal/stats"
)

// loadCounts is how many times the model has asked the shared data layer for
// usage and for quotas.
type loadCounts struct{ daily, sessions, quotas int64 }

func countLoads(src *fakeSource, quotas *fakeQuotas) loadCounts {
	return loadCounts{daily: src.dailyCalls.Load(), sessions: src.sessionsCalls.Load(), quotas: quotas.calls.Load()}
}

// startedModel is a registry-backed model after Init has settled, with the
// auto-refresh tick Init scheduled.
func startedModel(t *testing.T) (*model, *fakeSource, *fakeQuotas, pendingTick) {
	t.Helper()
	quotas := &fakeQuotas{resp: sampleQuotas()}
	m, src := newRegistryModel(t, quotas)
	ticks := drain(t, m, m.Init())
	auto := autoTicks(ticks)
	if len(auto) != 1 {
		t.Fatalf("Init scheduled %d auto-refresh ticks, want 1", len(auto))
	}
	return m, src, quotas, auto[0]
}

// deliver feeds one message through Update and settles what it starts.
func deliver(t *testing.T, m *model, msg tea.Msg) []pendingTick {
	t.Helper()
	_, cmd := m.Update(msg)
	return drain(t, m, cmd)
}

func TestInitLoadsEverythingOnceAndStartsBothTickers(t *testing.T) {
	quotas := &fakeQuotas{resp: sampleQuotas()}
	m, src := newRegistryModel(t, quotas)
	if !m.autoRefresh {
		t.Fatal("auto-refresh should be on by default")
	}
	ticks := drain(t, m, m.Init())

	if !m.loaded || !m.aggLoaded || !m.quotas.loaded || m.busy() {
		t.Fatalf("after Init: loaded=%v aggLoaded=%v quotas=%v busy=%v", m.loaded, m.aggLoaded, m.quotas.loaded, m.busy())
	}
	if got := countLoads(src, quotas); got.sessions != 1 || got.quotas != 1 || got.daily == 0 {
		t.Errorf("Init loads = %+v, want one sessions page, one quota fetch, and the daily series", got)
	}
	if src.auditCalls.Load() != 0 {
		t.Errorf("Init made %d audit-only calls (config, messages, detail); the TUI must not need them", src.auditCalls.Load())
	}

	var auto, clock int
	for _, tick := range ticks {
		switch tick.msg.(type) {
		case autoRefreshTickMsg:
			auto++
			if tick.after != autoRefreshInterval {
				t.Errorf("auto-refresh tick after %s, want %s", tick.after, autoRefreshInterval)
			}
		case clockTickMsg:
			clock++
			if tick.after != clockInterval {
				t.Errorf("clock tick after %s, want %s", tick.after, clockInterval)
			}
		default:
			t.Errorf("unexpected tick %T", tick.msg)
		}
	}
	if auto != 1 || clock != 1 {
		t.Errorf("Init scheduled %d auto and %d clock ticks, want one of each", auto, clock)
	}
}

func TestAutoRefreshTickReloadsUsageAndQuotasThenSchedulesTheNext(t *testing.T) {
	m, src, quotas, tick := startedModel(t)
	before := countLoads(src, quotas)

	next := deliver(t, m, tick.msg)

	after := countLoads(src, quotas)
	if after.sessions != before.sessions+1 || after.daily <= before.daily {
		t.Errorf("usage was not reloaded: %+v -> %+v", before, after)
	}
	if after.quotas != before.quotas+1 {
		t.Errorf("quotas were not reloaded: %d -> %d", before.quotas, after.quotas)
	}
	if m.busy() {
		t.Error("model still busy after the refresh settled")
	}
	if auto := autoTicks(next); len(auto) != 1 || auto[0].after != autoRefreshInterval {
		t.Fatalf("next ticks = %+v, want exactly one in %s", auto, autoRefreshInterval)
	}
	if len(next) != 1 {
		t.Errorf("a refresh scheduled %d ticks, want only the next auto-refresh (the clock runs its own chain)", len(next))
	}

	// And the chain keeps going.
	if auto := autoTicks(deliver(t, m, next[0].msg)); len(auto) != 1 {
		t.Fatalf("second tick scheduled %d follow-ups, want 1", len(auto))
	}
	if got := countLoads(src, quotas); got.quotas != before.quotas+2 {
		t.Errorf("quota fetches = %d, want %d", got.quotas, before.quotas+2)
	}
}

func TestAutoRefreshKeepsThePlaceTheUserIsLookingAt(t *testing.T) {
	m, _, _, tick := startedModel(t)
	deliver(t, m, windowSize(100, 30))
	press(t, m, "5", "s", "j", "j", "j", "6", "n", "j")
	if m.sessions.page != 2 || m.sessions.cursor != 1 || m.models.cursor != 3 {
		t.Fatalf("setup: page=%d cursor=%d models cursor=%d", m.sessions.page, m.sessions.cursor, m.models.cursor)
	}
	modelSort := m.models.sort

	deliver(t, m, tick.msg)

	if m.activeTab != tabSessions || m.sessions.page != 2 || m.sessions.cursor != 1 {
		t.Errorf("sessions moved under the user: tab=%v page=%d cursor=%d", m.activeTab, m.sessions.page, m.sessions.cursor)
	}
	if m.models.cursor != 3 || m.models.sort != modelSort {
		t.Errorf("models table moved: cursor=%d sort=%v", m.models.cursor, m.models.sort)
	}
}

func TestAutoRefreshWaitsWhileALoadIsInFlight(t *testing.T) {
	for name, hold := range map[string]func(m *model){
		"snapshot":  func(m *model) { m.loading = true },
		"sessions":  func(m *model) { m.sessionsLoading = true },
		"aggregate": func(m *model) { m.aggLoading = true },
		"quotas":    func(m *model) { m.quotas.loading = true },
	} {
		t.Run(name, func(t *testing.T) {
			m, src, quotas, tick := startedModel(t)
			before := countLoads(src, quotas)
			hold(m)

			next := deliver(t, m, tick.msg)

			if got := countLoads(src, quotas); got != before {
				t.Errorf("a tick stacked a load on a load: %+v -> %+v", before, got)
			}
			if auto := autoTicks(next); len(auto) != 1 {
				t.Fatalf("a skipped tick must still schedule the next one; got %d", len(auto))
			}
		})
	}
}

func TestAutoRefreshWaitsWhileAPickerOrFilterIsOpen(t *testing.T) {
	for name, keys := range map[string][]string{
		"time range picker": {"T"},
		"custom range form": {"T", "G", "enter"},
		"source picker":     {"S"},
		"filter prompt":     {"5", "/", "g", "p", "t"},
	} {
		t.Run(name, func(t *testing.T) {
			m, src, quotas, tick := startedModel(t)
			press(t, m, keys...)
			if !m.inputOpen() {
				t.Fatalf("setup: %v did not open an input", keys)
			}
			before := countLoads(src, quotas)

			next := deliver(t, m, tick.msg)

			if got := countLoads(src, quotas); got != before {
				t.Errorf("a tick reloaded under an open prompt: %+v -> %+v", before, got)
			}
			if !m.inputOpen() {
				t.Error("the tick closed the prompt")
			}
			if auto := autoTicks(next); len(auto) != 1 {
				t.Fatalf("a skipped tick must still schedule the next one; got %d", len(auto))
			}

			// Once the prompt is closed the next tick refreshes again.
			for presses := 0; m.inputOpen(); presses++ {
				if presses == 3 {
					t.Fatal("esc does not close the prompt")
				}
				press(t, m, "esc")
			}
			deliver(t, m, next[0].msg)
			if got := countLoads(src, quotas); got.quotas != before.quotas+1 || got.sessions != before.sessions+1 {
				t.Errorf("refresh did not resume after the prompt closed: %+v -> %+v", before, got)
			}
		})
	}
}

func TestHelpOverlayDoesNotPauseAutoRefresh(t *testing.T) {
	m, src, quotas, tick := startedModel(t)
	press(t, m, "?")
	before := countLoads(src, quotas)
	deliver(t, m, tick.msg)
	if got := countLoads(src, quotas); got.quotas != before.quotas+1 {
		t.Errorf("help paused auto-refresh: %+v -> %+v", before, got)
	}
	if !m.helpVisible {
		t.Error("the refresh closed the help overlay")
	}
}

func TestAutoRefreshToggle(t *testing.T) {
	m, src, quotas, first := startedModel(t)
	deliver(t, m, windowSize(100, 30))
	assertContains(t, plain(m.renderStatusBar()), "auto 60s")
	assertNotContains(t, plain(m.renderStatusBar()), "auto off")

	// Off: nothing is scheduled, and the tick already in flight is ignored.
	if ticks := press(t, m, "a"); len(ticks) != 0 {
		t.Fatalf("turning auto-refresh off scheduled %d ticks", len(ticks))
	}
	if m.autoRefresh {
		t.Fatal("a did not turn auto-refresh off")
	}
	assertContains(t, plain(m.renderStatusBar()), "auto off")
	assertNotContains(t, plain(m.renderStatusBar()), "auto 60s")
	before := countLoads(src, quotas)
	if ticks := deliver(t, m, first.msg); len(ticks) != 0 {
		t.Errorf("a tick delivered while off scheduled %d more", len(ticks))
	}
	if got := countLoads(src, quotas); got != before {
		t.Errorf("a tick delivered while off reloaded data: %+v -> %+v", before, got)
	}

	// On again: one fresh chain, 60 seconds out.
	ticks := press(t, m, "a")
	if len(ticks) != 1 || ticks[0].after != autoRefreshInterval {
		t.Fatalf("turning auto-refresh on scheduled %+v, want one tick in %s", ticks, autoRefreshInterval)
	}
	if _, ok := ticks[0].msg.(autoRefreshTickMsg); !ok {
		t.Fatalf("scheduled %T, want an auto-refresh tick", ticks[0].msg)
	}
	assertContains(t, plain(m.renderStatusBar()), "auto 60s")
	if got := countLoads(src, quotas); got != before {
		t.Errorf("toggling reloaded data by itself: %+v -> %+v", before, got)
	}

	// The tick from before the toggle is retired: delivering it must not start
	// a second chain alongside the new one.
	if stale := deliver(t, m, first.msg); len(stale) != 0 {
		t.Errorf("a tick from before the toggle scheduled %d follow-ups", len(stale))
	}
	if got := countLoads(src, quotas); got != before {
		t.Errorf("a tick from before the toggle reloaded data: %+v -> %+v", before, got)
	}
	if next := autoTicks(deliver(t, m, ticks[0].msg)); len(next) != 1 {
		t.Errorf("the new chain scheduled %d follow-ups, want 1", len(next))
	}
	if got := countLoads(src, quotas); got.quotas != before.quotas+1 {
		t.Errorf("the new chain did not refresh: %+v -> %+v", before, got)
	}
}

func TestAutoRefreshToggleIsTextWhileTyping(t *testing.T) {
	m, _, _, _ := startedModel(t)
	press(t, m, "5", "/", "a")
	if !m.autoRefresh {
		t.Error("typing \"a\" into a filter turned auto-refresh off")
	}
	if m.models.filterDraft != "a" {
		t.Errorf("filter draft = %q, want \"a\"", m.models.filterDraft)
	}
}

func TestManualRefreshReloadsUsageAndQuotasEvenWithAutoOff(t *testing.T) {
	m, src, quotas, _ := startedModel(t)
	press(t, m, "a")
	before := countLoads(src, quotas)

	ticks := press(t, m, "r")

	after := countLoads(src, quotas)
	if after.sessions != before.sessions+1 || after.daily <= before.daily || after.quotas != before.quotas+1 {
		t.Errorf("r did not reload usage and quotas: %+v -> %+v", before, after)
	}
	if len(ticks) != 0 {
		t.Errorf("a manual refresh scheduled %d ticks; it must not restart auto-refresh", len(ticks))
	}
	if m.autoRefresh {
		t.Error("a manual refresh turned auto-refresh back on")
	}
}

func TestClockTickOnlyRedraws(t *testing.T) {
	m, src, quotas, _ := startedModel(t)
	before := countLoads(src, quotas)

	ticks := deliver(t, m, clockTickMsg{})

	if got := countLoads(src, quotas); got != before {
		t.Errorf("the clock tick loaded data: %+v -> %+v", before, got)
	}
	if len(ticks) != 1 || ticks[0].after != clockInterval {
		t.Fatalf("clock tick scheduled %+v, want itself again in %s", ticks, clockInterval)
	}
	if _, ok := ticks[0].msg.(clockTickMsg); !ok {
		t.Errorf("clock tick scheduled %T", ticks[0].msg)
	}
}

func TestStatusBarShowsRefreshingWhileBusy(t *testing.T) {
	m := newTestModel(100, 30)
	assertContains(t, plain(m.renderStatusBar()), "auto 60s · updated just now")
	m.quotas.loading = true
	assertContains(t, plain(m.renderStatusBar()), "auto 60s · refreshing…")
	assertFrameFits(t, m, "refreshing")
}

func TestStaleResponsesAreDiscarded(t *testing.T) {
	m := newTestModel(100, 30)
	m.loadSeq, m.aggSeq, m.sessionsSeq = 5, 5, 5
	m.loading, m.aggLoading, m.sessionsLoading = true, true, true

	m.Update(snapshotLoadedMsg{seq: 4, sessionsSeq: 5, loadedAt: testNow})
	m.Update(aggregateLoadedMsg{seq: 4})
	m.Update(sessionsLoadedMsg{seq: 4})
	m.Update(snapshotLoadedMsg{seq: 4, err: errors.New("old failure")})

	if len(m.data.Daily.Days) != 30 || len(m.data.Sessions.Sessions) != 50 || len(m.data.AllOverview.Sources) == 0 {
		t.Error("a response from an abandoned load overwrote what is on screen")
	}
	if m.loadErr != nil {
		t.Errorf("an abandoned load's error surfaced: %v", m.loadErr)
	}
	if !m.loading || !m.aggLoading || !m.sessionsLoading {
		t.Error("an abandoned load's response marked the current load as finished")
	}

	// The current responses are applied.
	m.Update(snapshotLoadedMsg{seq: 5, sessionsSeq: 5, loadedAt: testNow, data: dashboardData{Daily: stats.DailyStats{Days: []stats.DayStats{{Date: "2026-07-20"}}}}})
	m.Update(aggregateLoadedMsg{seq: 5, all: source.AllSourcesOverview{Total: stats.OverviewStats{Sessions: 7}}})
	if len(m.data.Daily.Days) != 1 || m.loading {
		t.Errorf("current snapshot not applied: %d days, loading=%v", len(m.data.Daily.Days), m.loading)
	}
	if m.data.AllOverview.Total.Sessions != 7 || m.aggLoading {
		t.Error("current aggregate not applied, or the snapshot clobbered it")
	}
}

func TestSnapshotDoesNotOverwriteANewerSessionsPage(t *testing.T) {
	m, _, _, _ := startedModel(t)

	snapshot := m.loadAllForCurrent() // carries the page-1 query
	m.sessions.page = 2
	drain(t, m, m.loadSessions()) // the user paged on while it was in flight
	if m.data.Sessions.Page != 2 {
		t.Fatalf("setup: sessions page = %d, want 2", m.data.Sessions.Page)
	}

	drain(t, m, snapshot)

	if m.data.Sessions.Page != 2 || m.sessions.page != 2 {
		t.Errorf("the slower snapshot put page %d back on screen", m.data.Sessions.Page)
	}
	if m.loading || m.sessionsLoading {
		t.Errorf("loads did not settle: loading=%v sessionsLoading=%v", m.loading, m.sessionsLoading)
	}
}

// OD-3: "n" then "r" before page 2 arrives must not suppress the next
// automatic refresh, even when the abandoned page arrives last.
func TestRefreshSupersedesPendingPage(t *testing.T) {
	m, src, quotas, tick := startedModel(t)
	press(t, m, "6")
	_, page := m.Update(key("n"))
	if page == nil || !m.sessionsLoading {
		t.Fatal("expected an outstanding page request")
	}
	press(t, m, "r")
	drain(t, m, page)
	if m.busy() || m.data.Sessions.Page != 2 {
		t.Fatalf("after manual refresh: busy=%v page=%d", m.busy(), m.data.Sessions.Page)
	}
	before := countLoads(src, quotas)
	deliver(t, m, tick.msg)
	if after := countLoads(src, quotas); after.sessions != before.sessions+1 || after.quotas != before.quotas+1 {
		t.Fatalf("automatic refresh skipped: %+v -> %+v", before, after)
	}
}

// OD-4: the web preference switched from Codex page 3/3 (101 sessions)
// to Claude Code (44 sessions at 36 per page). Check the outgoing query.
func TestDisabledSourceStartsReplacementAtFirstPage(t *testing.T) {
	ctx := t.Context()
	settings, err := pricingalias.Open(ctx, filepath.Join(t.TempDir(), "dashboard-settings.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer settings.Close()
	reg := source.NewRegistry(source.SourceCodex)
	codex := &fakeSource{id: source.SourceCodex, data: sampleData()}
	claude := &fakeSource{id: source.SourceClaudeCode, data: sampleData()}
	codex.data.Sessions.Total, claude.data.Sessions.Total = 101, 44
	for _, src := range []*fakeSource{codex, claude} {
		if err := reg.Register(src); err != nil {
			t.Fatal(err)
		}
	}
	if err := reg.ConfigurePreferences(settings, nil); err != nil {
		t.Fatal(err)
	}
	m := newModel(reg, source.SourceCodex, Options{})
	m.width, m.height = 175, 53
	drain(t, m, m.Init())
	press(t, m, "6", "n", "n")
	if m.data.Sessions.Page != 3 {
		t.Fatal("expected to be on Codex page 3")
	}
	if err := settings.SetSourceEnabled(ctx, source.SourceCodex, false); err != nil {
		t.Fatal(err)
	}
	press(t, m, "r")
	query := claude.lastSessionQuery.Load()
	if m.selectedSource != source.SourceClaudeCode || query == nil || query.Page != 1 || m.data.Sessions.Page != 1 {
		t.Fatalf("replacement source=%s query=%+v page=%d", m.selectedSource, query, m.data.Sessions.Page)
	}
}

// OD-2: during the cold scan Claude is published before Codex. Neither the
// initial resize, an explicit refresh nor the aggregate may scan a pending
// source. Each published wrapper must become visible without a keypress.
func TestInitialIndexPublishesEachSourceWithoutRawQueries(t *testing.T) {
	reg := source.NewRegistry(source.SourceClaudeCode)
	register := func(id source.SourceID) *fakeSource {
		t.Helper()
		src := &fakeSource{id: id, data: sampleData()}
		if err := reg.Register(src); err != nil {
			t.Fatal(err)
		}
		return src
	}
	rawClaude, rawCodex := register(source.SourceClaudeCode), register(source.SourceCodex)
	progress := IndexProgress{Pending: []source.SourceID{source.SourceClaudeCode, source.SourceCodex}, Current: source.SourceClaudeCode}
	m := newModel(reg, source.SourceClaudeCode, Options{IndexProgress: func() IndexProgress { return progress }})
	drain(t, m, m.Init())
	deliver(t, m, tea.WindowSizeMsg{Width: 175, Height: 53})
	press(t, m, "r")
	frame := plain(assertFrameFits(t, m, "both indexing"))
	assertContains(t, frame, "Indexing", "claude_code", "codex")
	assertNotContains(t, frame, "0 sources", "sources unavailable", "updated never")
	press(t, m, "2", "a")
	assertContains(t, plain(m.render()), "Indexing")
	claude := register(source.SourceClaudeCode)
	progress = IndexProgress{Pending: []source.SourceID{source.SourceCodex}, Current: source.SourceCodex}
	deliver(t, m, clockTickMsg{})
	if !m.loaded || claude.sessionsCalls.Load() == 0 || len(m.data.AllOverview.Sources) != 1 {
		t.Fatal("first published source did not load")
	}
	press(t, m, "1")
	assertContains(t, plain(m.render()), "Partial totals", "codex")
	press(t, m, "2", "S", "j", "enter", "6", "s")
	assertContains(t, plain(m.render()), "Indexing")
	codex := register(source.SourceCodex)
	progress = IndexProgress{}
	deliver(t, m, clockTickMsg{})
	if m.busy() || !m.loaded || codex.sessionsCalls.Load() == 0 || len(m.data.AllOverview.Sources) != 2 {
		t.Fatal("second published source did not load")
	}
	press(t, m, "1")
	assertNotContains(t, plain(m.render()), "Indexing", "Partial totals")
	for _, src := range []*fakeSource{rawClaude, rawCodex} {
		if src.dailyCalls.Load() != 0 || src.sessionsCalls.Load() != 0 {
			t.Errorf("a query reached the raw %s source during indexing", src.id)
		}
	}
}

func TestChangingTheRangeAbandonsTheLoadInFlight(t *testing.T) {
	m, _, _, _ := startedModel(t)
	old := m.loadAllForCurrent()
	oldSeq := m.loadSeq

	// Pick another preset in the time-range picker.
	press(t, m, "T", "j", "enter")
	if m.loadSeq == oldSeq {
		t.Fatal("changing the range did not start a new load")
	}
	period := m.period
	loadedSeq := m.loadSeq

	drain(t, m, old)
	if m.loadSeq != loadedSeq || m.period != period || m.loading {
		t.Errorf("the abandoned load disturbed the model: seq=%d loading=%v", m.loadSeq, m.loading)
	}
}

func TestAFailedRefreshKeepsTheOldDataAndShowsABanner(t *testing.T) {
	m := newTestModel(100, 30)
	m.activeTab = tabDaily
	m.loadSeq = 3
	m.loading = true

	m.Update(snapshotLoadedMsg{seq: 3, err: errors.New("database is locked")})

	if len(m.data.Daily.Days) != 30 {
		t.Error("a failed refresh discarded the data on screen")
	}
	frame := plain(assertFrameFits(t, m, "failed refresh"))
	assertContains(t, frame, "ERROR database is locked", "Daily activity")

	// The next good snapshot clears it.
	m.loadSeq = 4
	m.Update(snapshotLoadedMsg{seq: 4, sessionsSeq: m.sessionsSeq, data: sampleData(), loadedAt: testNow})
	assertNotContains(t, plain(m.render()), "ERROR")
}
