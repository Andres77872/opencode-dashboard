package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	lipgloss "charm.land/lipgloss/v2"

	"opencode-dashboard/internal/source"
)

// Frame geometry. The frame is, top to bottom: optional error banner, status
// bar, tab bar, body panel, footer. Everything but the body has a fixed
// height, and the body gets exactly the rows that remain — so the footer is
// always the last row of the terminal, whatever the tab draws.
const (
	minWidth  = 60
	minHeight = 14

	// Bordered tabs cost four rows; below these sizes a one-row strip is used.
	borderedTabsMinHeight = 30
	borderedTabsMinWidth  = 80

	overlayBackground = "#171A1F"
)

func (m *model) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	v.WindowTitle = "opencode-dashboard"
	// The palette is dark whatever the terminal's theme is. Every styled run ends
	// in a reset, and the cells after it fall back to the terminal's own colours:
	// on a light theme that is near-white text on white. Bubble Tea sets these on
	// start and restores the user's colours on exit.
	v.BackgroundColor = lipgloss.Color(bg1)
	v.ForegroundColor = lipgloss.Color(text)
	return v
}

// render draws the whole frame. It never returns more than m.height rows or a
// row wider than m.width.
func (m *model) render() string {
	app := m.styles.App.Width(m.width).Height(m.height).MaxWidth(m.width).MaxHeight(m.height)
	if m.width < minWidth || m.height < minHeight {
		return app.Render(fmt.Sprintf("Terminal too small (%dx%d).\nopencode-dashboard needs at least %dx%d.", m.width, m.height, minWidth, minHeight))
	}

	parts := m.bannerLines()
	parts = append(parts, m.renderStatusBar(), m.renderTabs(), m.renderBody(m.bodyHeight()), m.renderFooter())
	return app.Render(lipgloss.JoinVertical(lipgloss.Left, parts...))
}

func (m *model) compactTabs() bool {
	return m.height < borderedTabsMinHeight || m.width < borderedTabsMinWidth
}

func (m *model) tabsHeight() int {
	if m.compactTabs() {
		return 1
	}
	return 4 // bordered tab (3) + spacer row
}

// bannerLines reserves a row for a failed reload or a partial overview.
func (m *model) bannerLines() []string {
	var err error
	switch {
	case m.activeTab == tabOverview:
		if m.aggLoaded {
			err = m.aggErr
		}
	case m.activeTab == tabQuotas:
	case m.loaded:
		err = m.loadErr
	}
	if err == nil {
		if m.activeTab == tabOverview && len(m.index.Pending) > 0 && m.aggLoaded && len(m.data.AllOverview.Sources) > 0 {
			text := "Partial totals • " + m.indexLabel()
			return []string{m.styles.BannerWarn.Width(m.width - 2).MaxHeight(1).Render(truncateWithEllipsis(text, m.width-6))}
		}
		return nil
	}
	text := "ERROR " + truncateWithEllipsis(oneLine(err.Error()), max(m.width-12, 10))
	return []string{m.styles.BannerError.Width(m.width - 2).MaxHeight(1).Render(text)}
}

func (m *model) indexLabel() string {
	parts := make([]string, 0, len(m.index.Pending))
	for _, id := range m.index.Pending {
		label := string(id)
		if id == m.index.Current && m.index.Total > 0 {
			label += fmt.Sprintf(" %d/%d", m.index.Done, m.index.Total)
		}
		parts = append(parts, label)
	}
	return "Indexing " + strings.Join(parts, " · ")
}

func (m *model) indexingTab() bool {
	if m.activeTab == tabOverview {
		return len(m.index.Pending) > 0
	}
	return m.activeTab != tabQuotas && m.waitingForIndex()
}

// bodyHeight is the number of rows left for the body panel.
func (m *model) bodyHeight() int {
	return max(m.height-1-m.tabsHeight()-1-len(m.bannerLines()), 3)
}

// contentSize is the interior of the body panel: what a tab may draw into.
func (m *model) contentSize() (width, height int) {
	return max(m.width-6, 1), max(m.bodyHeight()-2, 1)
}

func (m *model) renderStatusBar() string {
	s := m.styles
	inner := max(m.width-4, 10) // App padding + StatusBar padding
	sep := s.StatusMeta.Render(" │ ")

	// The Overview tab aggregates every source, so the per-source selection does
	// not apply there — show "All sources".
	srcLabel := sourceLabelOrID(m.srcInfo, m.selectedSource) + pickerCaret(m.width)
	if m.activeTab == tabOverview {
		srcLabel = "All sources"
	}
	title := s.StatusTitle.Render("opencode-dashboard")
	version := s.StatusMeta.Render(m.opts.Version)
	src := s.StatusMeta.Render("src: ") + s.StatusAccent.Render(srcLabel)
	rng := s.StatusMeta.Render("range: ") + s.StatusAccent.Render(periodLabel(m.period)+pickerCaret(m.width))
	state := s.StatusAccent.Render("ready")
	if m.indexingTab() {
		state = s.Warn.Background(lipgloss.Color(bg2)).Render("indexing")
	} else if !m.srcInfo.Available && m.activeTab != tabOverview && m.activeTab != tabQuotas {
		state = s.Danger.Background(lipgloss.Color(bg2)).Render("unavailable")
	}
	db := ""
	if m.srcInfo.Path != "" && m.activeTab != tabOverview && m.activeTab != tabQuotas {
		db = s.StatusMeta.Render("db: " + truncateWithEllipsis(m.srcInfo.Path, max(m.width/4, 18)))
	}

	auto := "auto off"
	if m.autoRefresh {
		auto = fmt.Sprintf("auto %ds", int(autoRefreshInterval.Seconds()))
	}
	fresh := "updated " + loadedLabel(m.lastLoaded, m.loaded, m.now())
	if m.indexingTab() {
		fresh = "indexing…"
	} else if m.busy() {
		fresh = "refreshing…"
	}
	rightFull := s.StatusMeta.Render(auto + " · " + fresh)
	rightAuto := s.StatusMeta.Render(auto)
	// Reserve room for the longest freshness label, so the left side does not
	// reflow every time "updated just now" turns into "updated 10s ago".
	reserveFull := max(lipgloss.Width(rightFull), lipgloss.Width(auto+" · updated just now"))

	join := func(segments ...string) string {
		kept := segments[:0:0]
		for _, segment := range segments {
			if segment != "" {
				kept = append(kept, segment)
			}
		}
		return strings.Join(kept, sep)
	}
	type variant struct {
		left, right string
		reserve     int
	}
	// Richest first; the auto-refresh indicator is the last thing to go.
	variants := []variant{
		{join(title+" "+version, src, rng, state, db), rightFull, reserveFull},
		{join(title+" "+version, src, rng, state), rightFull, reserveFull},
		{join(title, src, rng, state), rightFull, reserveFull},
		{join(title, src, rng), rightFull, reserveFull},
		{join(src, rng), rightFull, reserveFull},
		{join(src, rng), rightAuto, lipgloss.Width(rightAuto)},
	}
	for _, v := range variants {
		if inner-lipgloss.Width(v.left)-v.reserve < 2 {
			continue
		}
		gap := inner - lipgloss.Width(v.left) - lipgloss.Width(v.right)
		return s.StatusBar.Width(m.width - 2).MaxHeight(1).Render(v.left + strings.Repeat(" ", gap) + v.right)
	}
	return s.StatusBar.Width(m.width - 2).MaxHeight(1).Render(clipLine(join(src, rng), inner))
}

// pickerCaret returns a width-gated affordance hinting the value opens a picker.
func pickerCaret(width int) string {
	if width >= 90 {
		return " ▾"
	}
	return ""
}

func sourceLabelOrID(info source.SourceInfo, id source.SourceID) string {
	if info.Label != "" {
		return info.Label
	}
	return string(id)
}

func (m *model) renderTabs() string {
	// Full labels when the bar has room for them, short ones otherwise.
	row := m.tabRow(false)
	if lipgloss.Width(row) > m.width-2 {
		row = m.tabRow(true)
	}
	if m.compactTabs() {
		return m.styles.TabStrip.Width(m.width - 2).MaxHeight(1).Render(clipLine(row, m.width-2))
	}
	return m.styles.TabRow.Width(m.width - 2).Render(row)
}

// tabRow renders the tabs side by side: one-row chips when the bar is compact,
// bordered tabs otherwise.
func (m *model) tabRow(short bool) string {
	s := m.styles
	if m.compactTabs() {
		pad, gap := " ", ""
		if m.width < 70 {
			pad, gap = "", " "
		}
		chips := make([]string, 0, len(allTabs))
		for _, tab := range allTabs {
			label := pad + fmt.Sprintf("%d %s", tab.Index, tabLabel(tab, short)) + pad
			if tab.ID == m.activeTab {
				chips = append(chips, s.TabChipActive.Render(label))
				continue
			}
			chips = append(chips, s.TabChip.Render(label))
		}
		return strings.Join(chips, s.TabChip.Render(gap))
	}

	items := make([]string, 0, len(allTabs))
	for _, tab := range allTabs {
		label := fmt.Sprintf("%d %s", tab.Index, tabLabel(tab, short))
		if tab.ID == m.activeTab {
			items = append(items, s.TabActive.Render(label))
			continue
		}
		items = append(items, s.TabInactive.Render(label))
	}
	return lipgloss.JoinHorizontal(lipgloss.Left, items...)
}

// renderBody draws the body region: the active tab in its panel, or whichever
// overlay (help, a picker) currently replaces it.
func (m *model) renderBody(bodyHeight int) string {
	switch {
	case m.sourcePicker.visible:
		return m.renderSourcePicker(bodyHeight)
	case m.periodPicker.visible:
		return m.renderPeriodPicker(bodyHeight)
	case m.helpVisible:
		return m.renderHelp(bodyHeight)
	}

	panelWidth := m.width - 2
	width, height := m.contentSize()
	lines := fitLines(m.renderActiveTab(width, height), width, height)
	panel := m.styles.Panel.Width(panelWidth).Height(bodyHeight).Render(joinLines(lines...))
	return m.styles.ContentArea.Width(panelWidth).Height(bodyHeight).MaxHeight(bodyHeight).Render(panel)
}

// renderActiveTab returns the active tab's rows for a width x height interior.
func (m *model) renderActiveTab(width, height int) []string {
	s := m.styles
	if m.indexingTab() && (m.activeTab != tabOverview || !m.aggLoaded || len(m.data.AllOverview.Sources) == 0) {
		return []string{
			s.Accent.Render(truncateWithEllipsis(m.indexLabel(), width)),
			s.Muted.Render("Usage will appear as each source is ready."),
		}
	}
	switch m.activeTab {
	case tabOverview:
		if !m.aggLoaded {
			if m.aggErr != nil {
				return m.stateLines(width, "Could not load the overview", m.aggErr, "Press r to retry.")
			}
			return []string{s.Muted.Render("Loading overview across all sources…")}
		}
		return renderOverview(s, width, height, m.data, m.quotas, m.hasQuotas())
	case tabQuotas:
		return renderQuotas(s, width, height, m.quotas, m.hasQuotas(), m.now())
	}

	// Every other tab is scoped to the selected source.
	if !m.loaded {
		label := sourceLabelOrID(m.srcInfo, m.selectedSource)
		if m.loadErr != nil {
			return m.stateLines(width, "Could not load "+label, m.loadErr, "Press r to retry, or S to pick another source.")
		}
		return []string{s.Muted.Render("Loading " + label + "…")}
	}

	refreshing := m.loading || m.sessionsLoading
	switch m.activeTab {
	case tabDaily:
		return renderDaily(s, width, height, m.data.Daily, periodLabel(m.period), m.dailyMetric, m.dailyCursor)
	case tabProjects:
		return renderProjects(s, width, height, m.visibleProjectEntries(), len(m.data.Projects.Projects), m.tableView(m.projects.filterState, renderProjectSortLabel(m.projects.sort)))
	case tabTools:
		return renderTools(s, width, height, m.visibleToolEntries(), len(m.data.Tools.Tools), m.tableView(m.tools.filterState, renderToolSortLabel(m.tools.sort)))
	case tabModels:
		return renderModels(s, width, height, m.visibleModelEntries(), len(m.data.Models.Models), m.tableView(m.models.filterState, renderModelSortLabel(m.models.sort)))
	case tabSessions:
		return renderSessions(s, width, height, m.data.Sessions, sessionsViewState{
			cursor:      m.sessions.cursor,
			loading:     refreshing,
			filter:      m.sessions.filter,
			filterDraft: m.sessions.filterDraft,
			filterMode:  m.filterMode,
			sort:        m.sessions.sort,
		})
	default:
		return []string{"unknown tab"}
	}
}

func (m *model) tableView(state filterState, sortLabel string) tableViewState {
	return tableViewState{
		cursor:      state.cursor,
		loading:     m.loading,
		filter:      state.filter,
		filterDraft: state.filterDraft,
		filterMode:  m.filterMode,
		sortLabel:   sortLabel,
	}
}

// stateLines is the in-panel message for a tab that has nothing to show yet.
func (m *model) stateLines(width int, title string, err error, hint string) []string {
	return []string{
		m.styles.Danger.Render(truncateWithEllipsis(title, width)),
		m.styles.Muted.Render(truncateWithEllipsis(oneLine(err.Error()), width)),
		"",
		m.styles.Muted.Render(truncateWithEllipsis(hint, width)),
	}
}

// placeOverlay centres a box of rows in the body region. When the region is
// too short for the box it gives up blank rows first, then clips, so the
// overlay can never push the footer down.
func (m *model) placeOverlay(style lipgloss.Style, boxWidth int, lines []string, bodyHeight int) string {
	frame := style.GetVerticalFrameSize()
	if room := bodyHeight - frame; len(lines) > room {
		compact := make([]string, 0, len(lines))
		for _, line := range lines {
			if line != "" {
				compact = append(compact, line)
			}
		}
		lines = compact
		if len(lines) > room {
			lines = lines[:max(room, 1)]
		}
	}
	inner := max(boxWidth-style.GetHorizontalFrameSize(), 1)
	box := style.Width(boxWidth).Render(joinLines(fitLines(lines, inner, len(lines))...))
	placed := lipgloss.Place(m.width-2, bodyHeight, lipgloss.Center, lipgloss.Center, box,
		lipgloss.WithWhitespaceStyle(lipgloss.NewStyle().Background(lipgloss.Color(overlayBackground))))
	return joinLines(fitLines(strings.Split(placed, "\n"), m.width-2, bodyHeight)...)
}

func (m *model) overlayWidth(preferred int) int {
	return clamp(m.width-8, minWidth-8, preferred)
}

func (m *model) renderHelp(bodyHeight int) string {
	s := m.styles
	row := func(keys, action string) string {
		return "  " + s.Accent.Render(padRight(keys, 14)) + s.Text.Render(action)
	}
	// Every row fits the narrowest help box (48 columns inside), so nothing
	// here is ever cut — least of all the pointer to the web dashboard.
	lines := []string{
		s.PanelTitle.Render("Keyboard help"),
		s.Muted.Render("Monitoring only; drill-downs are in the web UI:"),
		"  " + s.Info.Render("opencode-dashboard web"),
		"",
		row("1-7  h/l ←/→", "jump to tab · previous/next tab"),
		row("S", "switch data source"),
		row("T", "time range (presets or custom)"),
		row("r", "refresh now"),
		row("a", fmt.Sprintf("auto-refresh every %ds on/off", int(autoRefreshInterval.Seconds()))),
		"",
		row("j/k  ↑/↓", "move rows/days · scroll quotas"),
		row("g/G", "top / bottom"),
		row("/", "filter the table"),
		row("s", "cycle the table sort"),
		row("n/p", "next / previous page (Sessions)"),
		row("t", "cycle the metric (Daily)"),
		"",
		row("?  Esc", "open / close this help"),
		row("q  Ctrl+C", "quit"),
	}
	style := s.HelpPanel
	if bodyHeight < len(lines)+style.GetVerticalFrameSize() {
		style = s.OverlayPanel // no vertical padding on short terminals
	}
	return m.placeOverlay(style, m.overlayWidth(60), lines, bodyHeight)
}

// footerHint is one key hint. Lower rank survives longer on a narrow footer.
type footerHint struct {
	text string
	rank int
}

func (m *model) renderFooter() string {
	inner := max(m.width-4, 10) // App padding + Footer padding
	render := func(text string) string {
		return m.styles.Footer.Width(m.width - 2).MaxHeight(1).Render(truncateWithEllipsis(text, inner))
	}

	switch {
	case m.notice != "":
		return render(m.notice)
	case m.filterMode:
		return render("FILTER • type to search this table • Enter apply • Esc cancel")
	case m.sourcePicker.visible:
		return render("DATA SOURCE • j/k move • Enter select • Esc cancel")
	case m.periodPicker.visible && m.periodPicker.mode == periodPickerCustom:
		return render("CUSTOM RANGE • YYYY-MM-DD • Tab switch field • Enter apply • Esc back")
	case m.periodPicker.visible:
		return render("TIME RANGE • j/k move • Enter apply • Esc cancel")
	case m.helpVisible:
		return render("HELP • ? or Esc close • q quit")
	}

	// Display order: this tab's keys, the shared controls, navigation, help.
	var hints []footerHint
	add := func(rank int, texts ...string) {
		for _, text := range texts {
			hints = append(hints, footerHint{text: text, rank: rank})
		}
	}
	switch m.activeTab {
	case tabDaily:
		add(1, "j/k day", "t metric:"+renderDailyMetricLabel(m.dailyMetric))
	case tabProjects:
		add(1, "j/k move", "/ filter", "s sort:"+renderProjectSortLabel(m.projects.sort))
	case tabTools:
		add(1, "j/k move", "/ filter", "s sort:"+renderToolSortLabel(m.tools.sort))
	case tabModels:
		add(1, "j/k move", "/ filter", "s sort:"+renderModelSortLabel(m.models.sort))
	case tabSessions:
		add(1, "j/k move", "n/p page", "/ filter", "s sort:"+renderSessionSortLabel(m.sessions.sort))
	case tabQuotas:
		add(4, "j/k scroll")
	}
	if tabIsTable(m.activeTab) || m.activeTab == tabDaily {
		add(5, "details: web UI")
	}
	if m.activeTab != tabOverview && m.activeTab != tabQuotas {
		add(2, "S source")
	}
	if m.activeTab != tabQuotas {
		add(2, "T range")
	}
	add(2, "r refresh")
	add(3, "a auto")
	add(4, "1-7 tabs")
	add(0, "? help", "q quit")

	// Keep the most important hints that fit, then print them in display order.
	const sep = " • "
	keep := make([]bool, len(hints))
	used := 0
	for rank := 0; rank <= 5; rank++ {
		for i, hint := range hints {
			if hint.rank != rank {
				continue
			}
			cost := lipgloss.Width(hint.text)
			if used > 0 {
				cost += lipgloss.Width(sep)
			}
			if used+cost <= inner {
				keep[i] = true
				used += cost
			}
		}
	}
	shown := make([]string, 0, len(hints))
	for i, hint := range hints {
		if keep[i] {
			shown = append(shown, hint.text)
		}
	}
	return render(strings.Join(shown, sep))
}
