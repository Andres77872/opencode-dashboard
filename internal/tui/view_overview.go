package tui

import (
	"fmt"
	"sort"
	"strings"

	lipgloss "charm.land/lipgloss/v2"

	"opencode-dashboard/internal/source"
	"opencode-dashboard/internal/stats"
)

// renderOverview renders the ALL-SOURCES monitor. Unlike every other tab (which
// is scoped to the selected source), the Overview merges data across all
// available sources. Cost is shown only per source — never as one combined
// number, since sources mix real spend with estimated API-equivalents.
//
// The tab is assembled from blocks ranked by importance, so a short terminal
// keeps the per-source table and the quota strip and sheds the detail panels.
func renderOverview(s styles, width, height int, data dashboardData, quotas quotaState, hasQuotas bool) []string {
	ao := data.AllOverview

	var statuses []stats.CostStatus
	activeSources := 0
	for _, src := range ao.Sources {
		statuses = append(statuses, resolveCostStatus(src.Overview.CostStatus, src.Overview.CostProvenance))
		if src.Overview.Sessions > 0 || src.Overview.Messages > 0 || src.Overview.Requests > 0 {
			activeSources++
		}
	}

	blocks := []block{{lines: renderOverviewKPIs(s, width, height, ao, activeSources)}}

	if len(ao.Errors) > 0 {
		ids := make([]string, 0, len(ao.Errors))
		for _, e := range ao.Errors {
			ids = append(ids, e.SourceID)
		}
		notice := "⚠ sources unavailable: " + strings.Join(ids, ", ")
		blocks = append(blocks, block{lines: []string{s.Danger.Render(truncateWithEllipsis(notice, width))}})
	}

	blocks = append(blocks,
		// The per-source table may lose trailing rows, never its heading.
		block{lines: renderSourceUsage(s, width, ao), min: 5},
		block{lines: renderQuotaStrip(s, width, quotas, hasQuotas), drop: 1, strip: true},
	)
	if days := combineTrend(ao.Sources); len(days) > 1 {
		blocks = append(blocks, block{lines: []string{renderActivitySparkline(s, width, days)}, drop: 3, strip: true})
	}
	blocks = append(blocks, block{
		lines: renderOverviewDetail(s, width, 0, ao), drop: 4, min: 4,
		fit: func(rows int) []string { return renderOverviewDetail(s, width, rows, ao) },
	})
	// The legend explains every marker the tab can show, including the
	// leaders' costs where the panel is wide enough to list them.
	if overviewSignalsWidth(width) >= topSignalsCostFrom {
		for _, m := range ao.TopModels[:min(topSignalsPerGroup, len(ao.TopModels))] {
			statuses = append(statuses, resolveCostStatus(m.CostStatus, m.CostProvenance))
		}
		for _, p := range ao.TopProjects[:min(topSignalsPerGroup, len(ao.TopProjects))] {
			statuses = append(statuses, resolveCostStatus(p.CostStatus, p.CostProvenance))
		}
	}
	if legend := renderProvenanceLegend(s, width, statuses...); legend != "" {
		blocks = append(blocks, block{lines: []string{legend}, drop: 2})
	}
	return stackBlocks(height, blocks...)
}

// renderOverviewKPIs renders the combined headline numbers (no combined cost).
// Tall terminals get full cards with a detail row; shorter ones a single strip
// so the per-source table keeps its rows.
func renderOverviewKPIs(s styles, width, height int, ao source.AllSourcesOverview, activeSources int) []string {
	ov := ao.Total
	if height >= 30 && width >= 90 {
		cardWidth := width / 5
		lastWidth := width - cardWidth*4 // the last card takes the remainder
		cards := []string{
			metricCard(s, "Sessions", formatInt(ov.Sessions), fmt.Sprintf("%d sources • %d days", len(ao.Sources), ov.Days), cardWidth),
			metricCard(s, "Messages", formatInt(ov.Messages), fmt.Sprintf("%.1f / session", ao.MessagesPerSession), cardWidth),
			metricCard(s, "Requests", formatInt(ov.Requests), "outbound attempts", cardWidth),
			metricCard(s, "Tokens", formatInt(totalTokens(ov)), formatTokensCompact(ov.Tokens), cardWidth),
			metricCard(s, "Sources active", fmt.Sprintf("%d / %d", activeSources, len(ao.Sources)), "with activity in range", lastWidth),
		}
		return strings.Split(lipgloss.JoinHorizontal(lipgloss.Top, cards...), "\n")
	}
	return renderKPIs(s, width, false, []kpi{
		{"Sessions", formatCompactInt(ov.Sessions)},
		{"Messages", formatCompactInt(ov.Messages)},
		{"Requests", formatCompactInt(ov.Requests)},
		{"Tokens", formatCompactInt(totalTokens(ov))},
		{"Active", fmt.Sprintf("%d/%d", activeSources, len(ao.Sources))},
	})
}

// renderSourceUsage builds the "Usage by source" table: per-source sessions,
// messages, outbound requests, tokens, that source's own cost, and its token
// share with a bar. Messages remain the transcript/history count; requests are
// assistant/API attempts and can therefore differ.
func renderSourceUsage(s styles, width int, ao source.AllSourcesOverview) []string {
	lines := []string{s.PanelTitle.Render("Usage by source")}
	if len(ao.Sources) == 0 {
		return append(lines, s.Muted.Render("No sources available"))
	}

	const barW = 16
	cols := fitColumns([]tableColumn[source.SourceOverview]{
		{title: "SOURCE", cell: func(src source.SourceOverview) string {
			label := src.Label
			if label == "" {
				label = src.SourceID
			}
			return oneLine(label)
		}},
		{title: "SESS", width: 7, right: true, from: 84, cell: func(src source.SourceOverview) string {
			return formatCompactInt(src.Overview.Sessions)
		}},
		{title: "MSGS", width: 8, right: true, cell: func(src source.SourceOverview) string {
			return formatCompactInt(src.Overview.Messages)
		}},
		{title: "REQS", width: 8, right: true, cell: func(src source.SourceOverview) string {
			return formatCompactInt(src.Overview.Requests)
		}},
		{title: "TOKENS", width: 9, right: true, from: 66, cell: func(src source.SourceOverview) string {
			return formatCompactInt(totalTokens(src.Overview))
		}},
		{title: "COST", width: 11, right: true, cell: func(src source.SourceOverview) string {
			return formatMoneyProv(s, src.Overview.Cost, src.Overview.CostStatus, src.Overview.CostProvenance, false)
		}},
		{title: "SHARE", width: 6, right: true, cell: func(src source.SourceOverview) string {
			return fmt.Sprintf("%.0f%%", src.TokenShare*100)
		}},
		{title: "TOKEN SHARE", width: barW, from: 96, cell: func(src source.SourceOverview) string {
			return s.Accent.Render(asciiBar(src.TokenShare, 1.0, barW))
		}},
	}, width)

	lines = append(lines, renderTableHeader(s, cols))
	return append(lines, renderTableRows(s, cols, ao.Sources, -1, len(ao.Sources))...)
}

// renderOverviewDetail lays out the secondary panels: the combined token mix
// and efficiency on the left, the cross-source leaders on the right. Narrow
// terminals stack them. rows caps the height (0 means no cap): each panel then
// lays itself out for the rows it gets rather than being cut off.
func renderOverviewDetail(s styles, width, rows int, ao source.AllSourcesOverview) []string {
	if rows <= 0 {
		rows = 1 << 20
	}
	efficiency := renderEfficiency(s, ao)

	// Side by side only when the leaders have the rows to say something.
	if width >= overviewTwoColumnsFrom && rows >= topSignalsMinRows {
		colWidth := overviewSignalsWidth(width)
		left := renderTokenDistribution(s, colWidth, rows, ao.TokenDistribution)
		// Efficiency follows only when its heading and a figure both fit.
		if rest := rows - len(left) - 1; rest >= 2 {
			left = append(append(left, ""), efficiency[:min(rest, len(efficiency))]...)
		}
		return joinColumns(s, left, renderTopSignals(s, colWidth, rows, ao), colWidth)
	}

	lines := renderTokenDistribution(s, width, rows, ao.TokenDistribution)
	if rest := rows - len(lines) - 1; rest >= topSignalsMinRows {
		lines = append(append(lines, ""), renderTopSignals(s, width, rest, ao)...)
	}
	if rest := rows - len(lines) - 1; rest >= 2 {
		lines = append(append(lines, ""), efficiency[:min(rest, len(efficiency))]...)
	}
	return lines
}

// joinColumns places two line lists side by side, the left padded to
// leftWidth, separated by a dim rule.
func joinColumns(s styles, left, right []string, leftWidth int) []string {
	rows := max(len(left), len(right))
	out := make([]string, 0, rows)
	rule := s.Muted.Render(" │ ")
	for i := 0; i < rows; i++ {
		var l, r string
		if i < len(left) {
			l = left[i]
		}
		if i < len(right) {
			r = right[i]
		}
		l = clipLine(l, leftWidth)
		out = append(out, l+strings.Repeat(" ", leftWidth-lipgloss.Width(l))+rule+r)
	}
	return out
}

// renderTokenDistribution renders the combined token mix as labelled bars in
// at most rows rows. When there is no room for all five kinds, the largest
// ones are kept (in their usual order).
func renderTokenDistribution(s styles, width, rows int, td stats.TokenStats) []string {
	tot := totalTokenStats(td)
	maxv := float64(max(tot, 1))
	type slice struct {
		label string
		value int64
	}
	slices := []slice{
		{"Input", td.Input}, {"Output", td.Output}, {"Reasoning", td.Reasoning},
		{"Cache read", td.Cache.Read}, {"Cache write", td.Cache.Write},
	}
	if keep := max(rows-1, 0); keep < len(slices) {
		order := make([]int, len(slices))
		for i := range order {
			order[i] = i
		}
		sort.SliceStable(order, func(i, j int) bool { return slices[order[i]].value > slices[order[j]].value })
		chosen := make(map[int]bool, keep)
		for _, idx := range order[:keep] {
			chosen[idx] = true
		}
		kept := make([]slice, 0, keep)
		for i, sl := range slices {
			if chosen[i] {
				kept = append(kept, sl)
			}
		}
		slices = kept
	}

	// Row: 11 label + 1 + bar(+" 100%") + 1 + 8 value.
	barWidth := clamp(width-11-1-1-8, 10, 30)
	lines := []string{s.PanelTitle.Render("Token distribution") + s.Muted.Render("  total "+formatCompactInt(tot))}
	for _, sl := range slices {
		lines = append(lines, fmt.Sprintf("%s %s %s", padRight(sl.label, 11),
			progressBarWithPercent(s, float64(sl.value), maxv, barWidth), padLeft(formatCompactInt(sl.value), 8)))
	}
	return lines
}

// renderEfficiency renders cost-neutral combined throughput ratios.
func renderEfficiency(s styles, ao source.AllSourcesOverview) []string {
	tpm := ao.TokensPerMessage
	return []string{
		s.PanelTitle.Render("Efficiency (combined)"),
		fmt.Sprintf("%s %.1f", padRight("Msgs / session", 18), ao.MessagesPerSession),
		fmt.Sprintf("%s %s", padRight("Tokens / message", 18), formatCompactInt(int64(avgTokenTotal(&tpm)))),
		s.Muted.Render(fmt.Sprintf("in %.0f / out %.0f / reason %.0f per msg", tpm.Input, tpm.Output, tpm.Reasoning)),
	}
}

const (
	// overviewTwoColumnsFrom is the tab width from which the detail panels
	// sit side by side.
	overviewTwoColumnsFrom = 72
	// topSignalsPerGroup is how many leaders each group lists at most.
	topSignalsPerGroup = 3
	// topSignalsMinRows is the smallest useful panel: its title, one group
	// heading, and two leaders.
	topSignalsMinRows = 4
	// topSignalsCostFrom is the panel width from which model and project
	// leaders also show their cost.
	topSignalsCostFrom = 56
)

// overviewSignalsWidth is the width the leaders panel gets in a tab this wide.
func overviewSignalsWidth(width int) int {
	if width >= overviewTwoColumnsFrom {
		return (width - 3) / 2
	}
	return width
}

// renderTopSignals renders the top models / projects / tools merged across
// sources, each row prefixed with its source, in at most rows rows. The
// shared aggregate ranks models and projects by tokens (costs are not
// comparable across sources), so tokens are the value shown, as in the web
// dashboard; a wide panel adds each leader's own cost. Short on rows, it lists
// fewer leaders per group and then fewer groups; a group never appears as a
// heading with nothing under it.
func renderTopSignals(s styles, width, rows int, ao source.AllSourcesOverview) []string {
	lines := []string{s.PanelTitle.Render("Top signals across sources")}
	const sourceW, valueW = 11, 10
	showCost := width >= topSignalsCostFrom
	nameW := width - sourceW - valueW - 2
	if showCost {
		nameW -= valueW + 1
	}
	nameW = max(nameW, 8)
	row := func(sourceID, name, value, cost string) string {
		text := fmt.Sprintf("%s %s %s", s.Muted.Render(padRight(sourceID, sourceW)), padRight(oneLine(name), nameW), padLeft(value, valueW))
		if showCost && cost != "" {
			text += " " + padLeft(cost, valueW)
		}
		return text
	}

	type group struct {
		title string
		rows  []string
	}
	var groups []group
	add := func(title string, count int, render func(i int) string) {
		if count == 0 {
			return
		}
		g := group{title: title}
		for i := 0; i < min(count, topSignalsPerGroup); i++ {
			g.rows = append(g.rows, render(i))
		}
		groups = append(groups, g)
	}
	add("Models · by tokens", len(ao.TopModels), func(i int) string {
		m := ao.TopModels[i]
		return row(m.SourceID, m.ModelID, formatCompactInt(totalTokenStats(m.Tokens))+" tok",
			formatMoneyProv(s, m.Cost, m.CostStatus, m.CostProvenance, false))
	})
	add("Projects · by tokens", len(ao.TopProjects), func(i int) string {
		p := ao.TopProjects[i]
		return row(p.SourceID, p.ProjectName, formatCompactInt(totalTokenStats(p.Tokens))+" tok",
			formatMoneyProv(s, p.Cost, p.CostStatus, p.CostProvenance, false))
	})
	add("Tools · by runs", len(ao.TopTools), func(i int) string {
		t := ao.TopTools[i]
		return row(t.SourceID, t.Name, formatCompactInt(t.Invocations)+" runs", "")
	})
	if len(groups) == 0 {
		return append(lines, s.Muted.Render("No model/project/tool data"))
	}

	// Each group costs a heading plus its leaders. Give up trailing groups
	// until the rest can show two leaders each, then share out the rows.
	avail := max(rows-1, 0)
	for len(groups) > 1 && avail < len(groups)*3 {
		groups = groups[:len(groups)-1]
	}
	spare := avail - len(groups)
	for i, g := range groups {
		share := spare / (len(groups) - i)
		if spare%(len(groups)-i) != 0 {
			share++ // earlier groups take the odd row
		}
		n := clamp(share, 0, len(g.rows))
		spare -= n
		if n == 0 {
			continue
		}
		lines = append(lines, s.Muted.Render(g.title))
		lines = append(lines, g.rows[:n]...)
	}
	return lines
}

var sparkGlyphs = []rune("▁▂▃▄▅▆▇█")

// renderActivitySparkline draws combined outbound requests per day as a
// one-row sparkline. Requests count assistant/API attempts, while Messages
// remains the transcript/history measure elsewhere in the overview.
func renderActivitySparkline(s styles, width int, days []stats.DayStats) string {
	title := s.PanelTitle.Render("Activity")
	var peak stats.DayStats
	for _, d := range days {
		if d.Requests >= peak.Requests {
			peak = d
		}
	}
	latest := days[len(days)-1]
	note := fmt.Sprintf("requests/day · peak %s on %s · latest %s",
		formatCompactInt(peak.Requests), renderDateLabel(peak.Date, false), formatCompactInt(latest.Requests))

	// Fixed parts: title + 2, spark, 2 + note. The note yields before the spark.
	room := width - lipgloss.Width(title) - 2
	sparkWidth := min(len(days), max(room-2-lipgloss.Width(note), 8), room)
	visible := days[len(days)-max(sparkWidth, 1):]
	spark := make([]rune, 0, len(visible))
	for _, d := range visible {
		level := 0
		if peak.Requests > 0 && d.Requests > 0 {
			level = clamp(int(float64(d.Requests)/float64(peak.Requests)*float64(len(sparkGlyphs)-1)+0.5), 1, len(sparkGlyphs)-1)
		}
		spark = append(spark, sparkGlyphs[level])
	}
	line := title + "  " + s.Accent.Render(string(spark))
	if rest := width - lipgloss.Width(line) - 2; rest >= 12 {
		line += "  " + s.Muted.Render(truncateWithEllipsis(note, rest))
	}
	return clipLine(line, width)
}

// combineTrend sums per-source daily trends by date into a single ascending series.
func combineTrend(sources []source.SourceOverview) []stats.DayStats {
	byDate := make(map[string]stats.DayStats)
	for _, src := range sources {
		for _, d := range src.Trend {
			agg := byDate[d.Date]
			agg.Date = d.Date
			agg.Sessions += d.Sessions
			agg.Messages += d.Messages
			agg.Requests += d.Requests
			agg.Cost += d.Cost
			agg.Tokens.Input += d.Tokens.Input
			agg.Tokens.Output += d.Tokens.Output
			agg.Tokens.Reasoning += d.Tokens.Reasoning
			agg.Tokens.Cache.Read += d.Tokens.Cache.Read
			agg.Tokens.Cache.Write += d.Tokens.Cache.Write
			byDate[d.Date] = agg
		}
	}
	dates := make([]string, 0, len(byDate))
	for dt := range byDate {
		dates = append(dates, dt)
	}
	sort.Strings(dates)
	out := make([]stats.DayStats, 0, len(dates))
	for _, dt := range dates {
		out = append(out, byDate[dt])
	}
	return out
}

func totalTokens(overviewData stats.OverviewStats) int64 {
	return totalTokenStats(overviewData.Tokens)
}
