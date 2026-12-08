package tui

import (
	"fmt"
	"strings"

	lipgloss "charm.land/lipgloss/v2"

	"opencode-dashboard/internal/stats"
)

type sessionsViewState struct {
	cursor      int
	loading     bool
	filter      string
	filterDraft string
	filterMode  bool
	sort        stats.SessionSortMode
}

type tableViewState struct {
	cursor      int
	loading     bool
	filter      string
	filterDraft string
	filterMode  bool
	sortLabel   string
}

// tableTab is everything a dense table tab shows, in the order it is laid
// out: heading, headline numbers, the table, an optional cost legend, the
// filter prompt while typing, and a status row.
type tableTab struct {
	title    string
	subtitle string
	kpis     []kpi
	header   string
	count    int                      // rows the table could show
	rows     func(limit int) []string // renders at most limit rows around the cursor
	empty    string
	legend   string
	status   string

	filterMode  bool
	filterDraft string
}

const (
	tableKPICardsFrom = 24 // tab height at which headline numbers become cards
	tableKPIStripFrom = 12 // below this the headline numbers give way to rows
	tableMinRows      = 3
)

// tableRowsBudget is how many table rows fit in a tab of this size, and how
// many rows the headline numbers (0, 1 strip, or 3 cards) and separators take.
func tableRowsBudget(width, height int, t tableTab) (rows, kpiRows, gaps int) {
	fixed := 3 // heading, table header, status
	if t.filterMode {
		fixed++
	}
	if t.legend != "" {
		fixed++
	}
	gaps = 2
	if len(t.kpis) > 0 {
		switch {
		case height >= tableKPICardsFrom && width >= 80 && width/len(t.kpis) >= 18:
			kpiRows = 3
		case height >= tableKPIStripFrom:
			kpiRows = 1
		}
	}
	rows = height - fixed - gaps - kpiRows
	if rows < tableMinRows && kpiRows > 0 {
		rows += kpiRows
		kpiRows = 0
	}
	if rows < tableMinRows {
		rows += gaps
		gaps = 0
	}
	return max(rows, 1), kpiRows, gaps
}

// renderTableTab lays a table tab out inside width x height. The table takes
// every row the chrome does not need; on short terminals the headline numbers
// shrink to a strip and then disappear so the table keeps its rows.
func renderTableTab(s styles, width, height int, t tableTab) []string {
	budget, kpiRows, gaps := tableRowsBudget(width, height, t)

	head := s.PanelTitle.Render(t.title)
	if room := width - lipgloss.Width(head) - 2; t.subtitle != "" && room >= 20 {
		head += s.Muted.Render("  " + truncateWithEllipsis(t.subtitle, room))
	}
	lines := []string{head}
	if kpiRows > 0 {
		lines = append(lines, renderKPIs(s, width, kpiRows == 3, t.kpis)...)
	}
	if gaps > 0 {
		lines = append(lines, "")
	}
	lines = append(lines, t.header)
	if t.count == 0 {
		lines = append(lines, s.Muted.Render("  "+truncateWithEllipsis(t.empty, width-2)))
	} else {
		lines = append(lines, t.rows(budget)...)
	}
	if t.legend != "" {
		lines = append(lines, t.legend)
	}
	if gaps > 0 {
		lines = append(lines, "")
	}
	if t.filterMode {
		lines = append(lines, s.FilterPrompt.Render(clipLine("/ "+t.filterDraft+"_", width)))
	}
	return append(lines, s.Muted.Render(truncateWithEllipsis(t.status, width)))
}

// tableStatus is the status row of a client-filtered table.
func tableStatus(state tableViewState, visible, total, budget int, noun string) string {
	status := fmt.Sprintf("%d of %d %s • sort: %s", visible, total, noun, state.sortLabel)
	if state.filter != "" {
		status += " • filter: " + state.filter
	}
	if note := windowNote(visible, state.cursor, budget); note != "" {
		status += " • " + note
	}
	if state.loading {
		status += " • refreshing"
	}
	return status
}

// fitInt formats an integer with thousands separators when that fits the
// column, and compactly ("12.3k") when it does not.
func fitInt(v int64, width int) string {
	if text := formatInt(v); len(text) <= width {
		return text
	}
	return formatCompactInt(v)
}

func renderModels(s styles, width, height int, items []stats.ModelEntry, total int, state tableViewState) []string {
	var totalSessions, totalMessages, maxTokens int64
	totalCost := 0.0
	costSeen := map[stats.CostStatus]bool{}
	for _, item := range items {
		totalSessions += item.Sessions
		totalMessages += item.Messages
		totalCost += item.Cost
		maxTokens = max(maxTokens, totalTokenStats(item.Tokens))
		costSeen[resolveCostStatus(item.CostStatus, item.CostProvenance)] = true
	}
	avgCostPerMsg := 0.0
	if totalMessages > 0 {
		avgCostPerMsg = totalCost / float64(totalMessages)
	}

	cols := []tableColumn[stats.ModelEntry]{
		{title: "MODEL", cell: func(m stats.ModelEntry) string { return oneLine(m.ModelID) }},
		{title: "PROVIDER", width: 12, from: 64, cell: func(m stats.ModelEntry) string { return oneLine(m.ProviderID) }},
		{title: "SESS", width: 6, right: true, cell: func(m stats.ModelEntry) string { return fitInt(m.Sessions, 6) }},
		{title: "MSG", width: 7, right: true, cell: func(m stats.ModelEntry) string { return fitInt(m.Messages, 7) }},
		{title: "AVG$", width: 8, right: true, from: 90, cell: func(m stats.ModelEntry) string {
			avg := 0.0
			if m.Messages > 0 {
				avg = m.Cost / float64(m.Messages)
			}
			return formatMoneyProv(s, avg, m.CostStatus, m.CostProvenance, true)
		}},
		{title: "COST", width: 10, right: true, cell: func(m stats.ModelEntry) string {
			return formatMoneyProv(s, m.Cost, m.CostStatus, m.CostProvenance, true)
		}},
		{title: "SHARE", width: 12, right: true, from: 100, cell: func(m stats.ModelEntry) string {
			return progressBarWithPercent(s, m.Cost, totalCost, 12)
		}},
	}
	if width >= 150 {
		token := func(title string, w int, pick func(stats.TokenStats) int64) tableColumn[stats.ModelEntry] {
			return tableColumn[stats.ModelEntry]{title: title, width: w, right: true, from: 150, cell: func(m stats.ModelEntry) string {
				return formatCompactInt(pick(m.Tokens))
			}}
		}
		cols = append(cols,
			token("IN", 7, func(t stats.TokenStats) int64 { return t.Input }),
			token("OUT", 7, func(t stats.TokenStats) int64 { return t.Output }),
			token("REAS", 7, func(t stats.TokenStats) int64 { return t.Reasoning }),
			token("C_RD", 7, func(t stats.TokenStats) int64 { return t.Cache.Read }),
			token("C_WR", 7, func(t stats.TokenStats) int64 { return t.Cache.Write }),
			tableColumn[stats.ModelEntry]{title: "AT/MSG", width: 8, right: true, from: 165, cell: func(m stats.ModelEntry) string {
				if m.AvgTokensPerMessage == nil {
					return "-"
				}
				return formatCompactInt(int64(avgTokenTotal(m.AvgTokensPerMessage)))
			}},
		)
	} else {
		cols = append(cols, tableColumn[stats.ModelEntry]{title: "TOKENS", width: 12, right: true, from: 120, cell: func(m stats.ModelEntry) string {
			return progressBarWithPercent(s, float64(totalTokenStats(m.Tokens)), float64(maxTokens), 12)
		}})
	}
	cols = fitColumns(cols, width)

	tab := tableTab{
		title:    "Models",
		subtitle: "usage and cost per model",
		header:   renderTableHeader(s, cols),
		count:    len(items),
		rows: func(limit int) []string {
			return renderTableRows(s, cols, items, state.cursor, limit)
		},
		empty:       "No assistant model usage found.",
		legend:      provenanceLegendFor(s, width, costSeen),
		filterMode:  state.filterMode,
		filterDraft: state.filterDraft,
	}
	if state.filter != "" {
		tab.empty = "No models match the current filter."
	}
	if len(items) > 0 {
		tab.kpis = []kpi{
			{"Models", formatInt(int64(len(items)))},
			{"Cost", formatMoney(totalCost)},
			{"Sessions", formatInt(totalSessions)},
			{"Avg $/msg", formatMoney(avgCostPerMsg)},
		}
	}
	budget, _, _ := tableRowsBudget(width, height, tab)
	tab.status = tableStatus(state, len(items), total, budget, "models")
	return renderTableTab(s, width, height, tab)
}

// provenanceLegendFor renders the legend from a set of seen cost statuses.
func provenanceLegendFor(s styles, width int, seen map[stats.CostStatus]bool) string {
	statuses := make([]stats.CostStatus, 0, len(seen))
	for st := range seen {
		if !isPlainCost(st) {
			statuses = append(statuses, st)
		}
	}
	if len(statuses) == 0 {
		return ""
	}
	return renderProvenanceLegend(s, width, statuses...)
}

func renderTools(s styles, width, height int, items []stats.ToolEntry, total int, state tableViewState) []string {
	var totalInvocations, totalSuccesses, totalFailures int64
	for _, item := range items {
		totalInvocations += item.Invocations
		totalSuccesses += item.Successes
		totalFailures += item.Failures
	}

	cols := fitColumns([]tableColumn[stats.ToolEntry]{
		{title: "TOOL", cell: func(t stats.ToolEntry) string { return oneLine(t.Name) }},
		{title: "RUNS", width: 7, right: true, cell: func(t stats.ToolEntry) string { return fitInt(t.Invocations, 7) }},
		{title: "OK", width: 7, right: true, from: 64, cell: func(t stats.ToolEntry) string { return fitInt(t.Successes, 7) }},
		{title: "ERR", width: 7, right: true, cell: func(t stats.ToolEntry) string {
			text := fitInt(t.Failures, 7)
			if t.Failures > 0 {
				return s.Danger.Render(text)
			}
			return text
		}},
		{title: "RATE", width: 7, right: true, cell: func(t stats.ToolEntry) string {
			return renderToolRate(s, t.Successes, t.Failures)
		}},
		{title: "SESS", width: 7, right: true, from: 70, cell: func(t stats.ToolEntry) string { return fitInt(t.Sessions, 7) }},
		{title: "SHARE", width: 12, right: true, from: 100, cell: func(t stats.ToolEntry) string {
			return progressBarWithPercent(s, float64(t.Invocations), float64(totalInvocations), 12)
		}},
		{title: "STATUS", width: 6, right: true, from: 116, cell: func(t stats.ToolEntry) string {
			return renderToolStatus(s, t.Successes, t.Failures)
		}},
	}, width)

	tab := tableTab{
		title:    "Tools",
		subtitle: "runs per tool; rate is successes over finished runs",
		header:   renderTableHeader(s, cols),
		count:    len(items),
		rows: func(limit int) []string {
			return renderTableRows(s, cols, items, state.cursor, limit)
		},
		empty:       "No tool invocation data found.",
		filterMode:  state.filterMode,
		filterDraft: state.filterDraft,
	}
	if state.filter != "" {
		tab.empty = "No tools match the current filter."
	}
	if len(items) > 0 {
		tab.kpis = []kpi{
			{"Tools", formatInt(int64(len(items)))},
			{"Runs", formatInt(totalInvocations)},
			{"Failures", formatInt(totalFailures)},
			{"Success", formatToolRate(totalSuccesses, totalFailures)},
		}
	}
	budget, _, _ := tableRowsBudget(width, height, tab)
	tab.status = tableStatus(state, len(items), total, budget, "tools")
	return renderTableTab(s, width, height, tab)
}

func renderProjects(s styles, width, height int, items []stats.ProjectEntry, total int, state tableViewState) []string {
	var totalSessions, totalMessages int64
	totalCost := 0.0
	costSeen := map[stats.CostStatus]bool{}
	for _, item := range items {
		totalSessions += item.Sessions
		totalMessages += item.Messages
		totalCost += item.Cost
		costSeen[resolveCostStatus(item.CostStatus, item.CostProvenance)] = true
	}

	cols := fitColumns([]tableColumn[stats.ProjectEntry]{
		{title: "PROJECT", cell: func(p stats.ProjectEntry) string { return oneLine(p.ProjectName) }},
		{title: "SESS", width: 7, right: true, cell: func(p stats.ProjectEntry) string { return fitInt(p.Sessions, 7) }},
		{title: "MSG", width: 7, right: true, cell: func(p stats.ProjectEntry) string { return fitInt(p.Messages, 7) }},
		{title: "TOK", width: 7, right: true, from: 70, cell: func(p stats.ProjectEntry) string {
			return formatCompactInt(totalTokenStats(p.Tokens))
		}},
		{title: "COST", width: 10, right: true, cell: func(p stats.ProjectEntry) string {
			return formatMoneyProv(s, p.Cost, p.CostStatus, p.CostProvenance, true)
		}},
		{title: "SHARE", width: 12, right: true, from: 96, cell: func(p stats.ProjectEntry) string {
			return progressBarWithPercent(s, p.Cost, totalCost, 12)
		}},
		{title: "AVG/S", width: 9, right: true, from: 110, cell: func(p stats.ProjectEntry) string {
			avg := 0.0
			if p.Sessions > 0 {
				avg = p.Cost / float64(p.Sessions)
			}
			return formatMoneyProv(s, avg, p.CostStatus, p.CostProvenance, true)
		}},
	}, width)

	tab := tableTab{
		title:    "Projects",
		subtitle: "activity and cost per project",
		header:   renderTableHeader(s, cols),
		count:    len(items),
		rows: func(limit int) []string {
			return renderTableRows(s, cols, items, state.cursor, limit)
		},
		empty:       "No project activity found.",
		legend:      provenanceLegendFor(s, width, costSeen),
		filterMode:  state.filterMode,
		filterDraft: state.filterDraft,
	}
	if state.filter != "" {
		tab.empty = "No projects match the current filter."
	}
	if len(items) > 0 {
		tab.kpis = []kpi{
			{"Projects", formatInt(int64(len(items)))},
			{"Sessions", formatInt(totalSessions)},
			{"Messages", formatInt(totalMessages)},
			{"Cost", formatMoney(totalCost)},
		}
	}
	budget, _, _ := tableRowsBudget(width, height, tab)
	tab.status = tableStatus(state, len(items), total, budget, "projects")
	return renderTableTab(s, width, height, tab)
}

func renderSessions(s styles, width, height int, list stats.SessionList, state sessionsViewState) []string {
	// Cost headlines cover the sessions whose cost is known; one unknown
	// session must not drag the average toward zero.
	pageCost, maxCost := 0.0, 0.0
	var avgStatus, maxCostStatus stats.CostStatus
	var maxCostProvenance *stats.CostProvenance
	var pageMessages int64
	known := 0
	costSeen := map[stats.CostStatus]bool{}
	for _, item := range list.Sessions {
		pageMessages += item.MessageCount
		status := resolveCostStatus(item.CostStatus, item.CostProvenance)
		costSeen[status] = true
		if status == stats.CostMissing {
			continue
		}
		known++
		pageCost += item.Cost
		avgStatus = mergeCostStatus(avgStatus, status)
		if known == 1 || item.Cost > maxCost {
			maxCost, maxCostStatus, maxCostProvenance = item.Cost, item.CostStatus, item.CostProvenance
		}
	}
	pageAvg, pageMax := "Unknown", "Unknown"
	if known > 0 {
		pageAvg = plainCostProv(pageCost/float64(known), avgStatus, nil)
		pageMax = plainCostProv(maxCost, maxCostStatus, maxCostProvenance)
	}

	// The page is ordered by start time (newest/oldest), so that is the time
	// shown; local clock, because this is a live monitor.
	timeLayout, timeWidth := "01-02 15:04", 11
	if width >= 100 {
		timeLayout, timeWidth = "2006-01-02 15:04", 16
	}
	cols := fitColumns([]tableColumn[stats.SessionEntry]{
		{title: "TITLE", cell: func(e stats.SessionEntry) string {
			if title := strings.TrimSpace(oneLine(e.Title)); title != "" {
				return title
			}
			return "(untitled)"
		}},
		{title: "PROJECT", width: 16, from: 64, cell: func(e stats.SessionEntry) string { return oneLine(e.ProjectName) }},
		{title: "STARTED", width: timeWidth, cell: func(e stats.SessionEntry) string {
			started := e.TimeCreated
			if started.IsZero() {
				started = e.TimeUpdated
			}
			if started.IsZero() {
				return "-"
			}
			return started.Local().Format(timeLayout)
		}},
		{title: "MSG", width: 6, right: true, cell: func(e stats.SessionEntry) string { return fitInt(e.MessageCount, 6) }},
		{title: "COST", width: 10, right: true, cell: func(e stats.SessionEntry) string {
			return formatMoneyProv(s, e.Cost, e.CostStatus, e.CostProvenance, true)
		}},
		{title: "SHARE", width: 12, right: true, from: 110, cell: func(e stats.SessionEntry) string {
			return progressBarWithPercent(s, e.Cost, pageCost, 12)
		}},
	}, width)

	tab := tableTab{
		title:    "Sessions",
		subtitle: "one page at a time; cost share is within the page",
		header:   renderTableHeader(s, cols),
		count:    len(list.Sessions),
		rows: func(limit int) []string {
			return renderTableRows(s, cols, list.Sessions, state.cursor, limit)
		},
		empty:       "No sessions in this range.",
		legend:      provenanceLegendFor(s, width, costSeen),
		filterMode:  state.filterMode,
		filterDraft: state.filterDraft,
	}
	if state.filter != "" {
		tab.empty = "No sessions match the current filter."
	}
	if len(list.Sessions) > 0 {
		tab.kpis = []kpi{
			{"Sessions", formatInt(list.Total)},
			{"Page msgs", formatInt(pageMessages)},
			{"Page avg", pageAvg},
			{"Page max", pageMax},
		}
	}

	budget, _, _ := tableRowsBudget(width, height, tab)
	status := fmt.Sprintf("page %d/%d • %d of %d sessions • sort: %s", max(list.Page, 1), totalSessionPages(list), len(list.Sessions), list.Total, renderSessionSortLabel(state.sort))
	if state.filter != "" {
		status += " • filter: " + state.filter
	}
	if note := windowNote(len(list.Sessions), state.cursor, budget); note != "" {
		status += " • " + note
	}
	if state.loading {
		status += " • refreshing"
	}
	tab.status = status
	return renderTableTab(s, width, height, tab)
}

func renderSessionSortLabel(mode stats.SessionSortMode) string {
	switch mode {
	case stats.SessionSortOldest:
		return "oldest"
	case stats.SessionSortCost:
		return "cost"
	case stats.SessionSortMessages:
		return "messages"
	default:
		return "newest"
	}
}

func totalSessionPages(list stats.SessionList) int {
	if list.PageSize <= 0 || list.Total <= 0 {
		return 1
	}
	pages := int((list.Total + int64(list.PageSize) - 1) / int64(list.PageSize))
	if pages < 1 {
		return 1
	}
	return pages
}
