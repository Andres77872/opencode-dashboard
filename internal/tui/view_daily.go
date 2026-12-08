package tui

import (
	"fmt"
	"math"
	"strings"

	lipgloss "charm.land/lipgloss/v2"

	"opencode-dashboard/internal/stats"
)

// Daily row geometry: "> " gutter, date, trend glyph, bar, value, and as many
// of the other metrics as the terminal has room for beside a readable bar.
const (
	dailyValueWidth     = 10 // "~$12345.67"
	dailySecondaryWidth = 11 // "999.9k sess"
	dailyBarMaxWidth    = 60 // keeps values next to their bars on wide terminals
	dailyBarMinWidth    = 30 // the bar keeps at least this much before a column is added
	dailySecondaryFrom  = 70
	dailyKPIRowsFrom    = 24
)

// dailyRowsBudget is how many day rows fit under the heading (and over the
// footer and legend) of a Daily tab of this size.
func dailyRowsBudget(width, height int, legend bool) (rows int, showKPI, showFooter bool) {
	rows = height - 3 // title, summary, separator
	if showKPI = height >= dailyKPIRowsFrom && width >= 80; showKPI {
		rows -= 4 // three card rows + separator
	}
	if showFooter = rows >= 7; showFooter {
		rows -= 2 // separator + selected-day row
	}
	if legend && rows >= 7 {
		rows -= 2 // separator + legend row
	}
	return max(rows, 1), showKPI, showFooter
}

// renderDaily renders the per-day (or per-hour) series for the selected
// source. cursor selects a row; a negative cursor follows the latest bucket.
func renderDaily(s styles, width, height int, daily stats.DailyStats, period string, metric dailyMetric, cursor int) []string {
	isHourly := daily.Granularity == stats.GranularityHour
	metricLabel := renderDailyMetricLabel(metric)
	if daily.SourceID == "codex" && metric == dailyMetricCost {
		metricLabel = "API cost estimate (USD)"
	}
	heading := "Daily activity"
	if isHourly {
		heading = "Hourly activity"
	}
	title := s.PanelTitle.Render(truncateWithEllipsis(fmt.Sprintf("%s • %s • %s", heading, period, metricLabel), width))
	if len(daily.Days) == 0 {
		return []string{title, "", s.Muted.Render("No activity in this range.")}
	}
	if cursor < 0 || cursor >= len(daily.Days) {
		cursor = len(daily.Days) - 1
	}

	total, peakValue, maxValue := 0.0, 0.0, 0.0
	peakDay := daily.Days[0]
	for i, day := range daily.Days {
		value := dailyMetricValue(day, metric)
		total += value
		if i == 0 || value > peakValue {
			peakValue, peakDay = value, day
		}
		maxValue = max(maxValue, value)
	}

	// Hourly series spanning several dates need the day to stay unambiguous.
	multiDayHours := isHourly && len(daily.Days[0].Date) >= 10 && len(daily.Days[len(daily.Days)-1].Date) >= 10 &&
		daily.Days[0].Date[:10] != daily.Days[len(daily.Days)-1].Date[:10]
	dateLabel := func(date string) string {
		if multiDayHours && len(date) >= 13 {
			return date[8:10] + " " + date[11:13] + "h"
		}
		return renderDateLabel(date, isHourly)
	}
	dateWidth := lipgloss.Width(dateLabel(daily.Days[0].Date))

	// The other metrics ride along as extra columns while the bar stays
	// readable; the first one appears from dailySecondaryFrom columns.
	barWidth := width - tableRowPrefix - dateWidth - 1 - 1 - 1 - 1 - dailyValueWidth
	secondaries := 0
	if width >= dailySecondaryFrom {
		secondaries = clamp((barWidth-dailyBarMinWidth)/(1+dailySecondaryWidth), 1, len(dailySecondaryOrder)-1)
	}
	barWidth = clamp(barWidth-secondaries*(1+dailySecondaryWidth), 4, dailyBarMaxWidth)

	// The legend explains the cost markers on screen. Cost shown as the bars'
	// metric carries every marker; as an extra column it is plain text, where
	// only the "~" of an estimate needs explaining.
	costSeen := map[stats.CostStatus]bool{}
	costColumn := false
	for _, other := range dailySecondaryMetrics(metric, secondaries) {
		costColumn = costColumn || other == dailyMetricCost
	}
	if metric == dailyMetricCost || costColumn {
		for _, day := range daily.Days {
			status := resolveCostStatus(day.CostStatus, day.CostProvenance)
			if metric == dailyMetricCost || status == stats.CostApproximate || status == stats.CostEstimatedAPIEquivalent {
				costSeen[status] = true
			}
		}
	}
	legend := provenanceLegendFor(s, width, costSeen)

	rowBudget, showKPI, showFooter := dailyRowsBudget(width, height, legend != "")
	blocks := []block{{lines: []string{
		title,
		s.Muted.Render(truncateWithEllipsis(renderDailySummary(daily, metric, isHourly, width >= 80, showKPI), width)),
	}}}
	if showKPI {
		avgLabel, bucketLabel := "Avg/day", "Days"
		if isHourly {
			avgLabel, bucketLabel = "Avg/hour", "Hours"
		}
		blocks = append(blocks, block{drop: 2, lines: renderKPIs(s, width, true, []kpi{
			{"Total", renderDailyMetricValueWithProvenance(metric, total, daily.CostStatus, daily.CostProvenance, true)},
			{avgLabel, renderDailyMetricValueWithProvenance(metric, total/float64(len(daily.Days)), daily.CostStatus, daily.CostProvenance, true)},
			{"Peak", renderDailyMetricValueWithProvenance(metric, peakValue, peakDay.CostStatus, peakDay.CostProvenance, true)},
			{bucketLabel, formatInt(int64(len(daily.Days)))},
		})})
	}

	start, end := tableWindow(len(daily.Days), cursor, rowBudget)
	rows := make([]string, 0, end-start)
	for i := start; i < end; i++ {
		day := daily.Days[i]
		value := dailyMetricValue(day, metric)
		bar := asciiBar(value, maxValue, barWidth)
		if bar == "" {
			bar = strings.Repeat("·", min(3, barWidth))
		}
		primary := renderDailyMetricValue(metric, value, true)
		if metric == dailyMetricCost {
			primary = formatMoneyProv(s, value, day.CostStatus, day.CostProvenance, true)
		}
		rowText := fmt.Sprintf("%s %s %s %s",
			padRight(dateLabel(day.Date), dateWidth),
			renderDailyTrendGlyph(s, daily.Days, i, metric),
			padRight(s.Accent.Render(bar), barWidth),
			padLeft(primary, dailyValueWidth))
		for _, value := range renderDailySecondaries(day, metric, secondaries) {
			rowText += " " + s.Muted.Render(padLeft(value, dailySecondaryWidth))
		}
		if i == cursor {
			rows = append(rows, s.TableRowActive.Render("> "+rowText))
		} else {
			rows = append(rows, s.TableRow.Render("  "+rowText))
		}
	}
	blocks = append(blocks, block{lines: rows, min: 1})

	if showFooter {
		footer := renderDailyFooter(daily.Days[cursor], isHourly, width >= 60)
		if note := windowNote(len(daily.Days), cursor, rowBudget); note != "" {
			footer += " • " + note
		}
		blocks = append(blocks, block{drop: 1, lines: []string{s.Muted.Render(truncateWithEllipsis(footer, width))}})
	}
	if legend != "" {
		blocks = append(blocks, block{drop: 3, lines: []string{legend}})
	}
	return stackBlocks(height, blocks...)
}

func renderDateLabel(date string, isHourly bool) string {
	if isHourly {
		if len(date) >= 16 {
			return date[11:13] + "h"
		}
		return date
	}
	if len(date) >= 10 {
		return date[5:10]
	}
	return date
}

func renderDailyMetricLabel(metric dailyMetric) string {
	switch metric {
	case dailyMetricSessions:
		return "sessions"
	case dailyMetricMessages:
		return "messages"
	case dailyMetricRequests:
		return "requests"
	case dailyMetricTokens:
		return "tokens"
	default:
		return "cost"
	}
}

func dailyMetricValue(day stats.DayStats, metric dailyMetric) float64 {
	switch metric {
	case dailyMetricSessions:
		return float64(day.Sessions)
	case dailyMetricMessages:
		return float64(day.Messages)
	case dailyMetricRequests:
		return float64(day.Requests)
	case dailyMetricTokens:
		return float64(totalDayTokens(day.Tokens))
	default:
		return day.Cost
	}
}

func renderDailyMetricValue(metric dailyMetric, value float64, compact bool) string {
	if metric == dailyMetricCost {
		return formatMoney(value)
	}

	rounded := int64(math.Round(value))
	if compact {
		return formatCompactInt(rounded)
	}
	return formatInt(rounded)
}

func renderDailyMetricValueWithProvenance(metric dailyMetric, value float64, status stats.CostStatus, provenance *stats.CostProvenance, compact bool) string {
	if metric == dailyMetricCost {
		return plainCostProv(value, status, provenance)
	}
	return renderDailyMetricValue(metric, value, compact)
}

// renderDailySummary is the one-line digest under the Daily title. cards says
// the headline cards are on screen: the line then leaves the totals to them
// and keeps what they do not show (the latest change, and when the peak was).
func renderDailySummary(daily stats.DailyStats, metric dailyMetric, isHourly, full, cards bool) string {
	if len(daily.Days) == 0 {
		return ""
	}

	total := 0.0
	peak := daily.Days[0]
	peakValue := dailyMetricValue(peak, metric)
	for _, day := range daily.Days {
		value := dailyMetricValue(day, metric)
		total += value
		if value > peakValue {
			peak = day
			peakValue = value
		}
	}

	avgLabel := "Avg/day"
	peakLabel := "Peak"
	if isHourly {
		avgLabel = "Avg/hour"
		peakLabel = "Peak hour"
	}

	var parts []string
	if !cards {
		parts = append(parts,
			fmt.Sprintf("Total %s", renderDailyMetricValueWithProvenance(metric, total, daily.CostStatus, daily.CostProvenance, true)),
			fmt.Sprintf("%s %s", avgLabel, renderDailyMetricValueWithProvenance(metric, total/float64(len(daily.Days)), daily.CostStatus, daily.CostProvenance, true)),
		)
		if !full {
			return strings.Join(parts, " • ")
		}
	}

	if len(daily.Days) > 1 {
		latest := daily.Days[len(daily.Days)-1]
		previous := daily.Days[len(daily.Days)-2]
		latestLabel := renderDateLabel(latest.Date, isHourly)
		previousLabel := renderDateLabel(previous.Date, isHourly)
		parts = append(parts, fmt.Sprintf("Latest %s %s vs %s", latestLabel, renderDailyDelta(latest, previous, metric), previousLabel))
	}

	if cards {
		parts = append(parts, fmt.Sprintf("%s on %s", peakLabel, renderDateLabel(peak.Date, isHourly)))
	} else {
		parts = append(parts, fmt.Sprintf("%s %s %s", peakLabel, renderDateLabel(peak.Date, isHourly), renderDailyMetricValueWithProvenance(metric, peakValue, peak.CostStatus, peak.CostProvenance, true)))
	}
	return strings.Join(parts, " • ")
}

// renderDailyFooter spells out every metric of the selected bucket, so the
// cursor doubles as a one-row detail view.
func renderDailyFooter(day stats.DayStats, isHourly bool, full bool) string {
	label := renderDateLabel(day.Date, isHourly)
	if isHourly && len(day.Date) >= 13 {
		label = day.Date[5:10] + " " + day.Date[11:13] + "h"
	}
	cost := plainCostProv(day.Cost, day.CostStatus, day.CostProvenance)
	if !full {
		return fmt.Sprintf("%s • %s", label, cost)
	}
	return fmt.Sprintf(
		"%s • %s • %s sessions • %s messages • %s requests • %s tokens",
		label,
		cost,
		formatInt(day.Sessions),
		formatInt(day.Messages),
		formatInt(day.Requests),
		formatCompactInt(totalDayTokens(day.Tokens)),
	)
}

// dailySecondaryOrder is the order the other metrics join a Daily row in:
// sessions first (cost when sessions is what the bars show).
var dailySecondaryOrder = []dailyMetric{dailyMetricSessions, dailyMetricCost, dailyMetricMessages, dailyMetricRequests, dailyMetricTokens}

// dailySecondaryMetrics returns the first n metrics other than the one the
// bars show.
func dailySecondaryMetrics(metric dailyMetric, n int) []dailyMetric {
	out := make([]dailyMetric, 0, max(n, 0))
	for _, other := range dailySecondaryOrder {
		if len(out) >= n {
			break
		}
		if other != metric {
			out = append(out, other)
		}
	}
	return out
}

// renderDailySecondaries renders those metrics for one bucket, each labelled
// so the row needs no column header.
func renderDailySecondaries(day stats.DayStats, metric dailyMetric, n int) []string {
	others := dailySecondaryMetrics(metric, n)
	out := make([]string, 0, len(others))
	for _, other := range others {
		switch other {
		case dailyMetricSessions:
			out = append(out, formatCompactInt(day.Sessions)+" sess")
		case dailyMetricCost:
			out = append(out, plainCostProv(day.Cost, day.CostStatus, day.CostProvenance))
		case dailyMetricMessages:
			out = append(out, formatCompactInt(day.Messages)+" msgs")
		case dailyMetricRequests:
			out = append(out, formatCompactInt(day.Requests)+" reqs")
		case dailyMetricTokens:
			out = append(out, formatCompactInt(totalDayTokens(day.Tokens))+" tok")
		}
	}
	return out
}

// renderDailyTrendGlyph compares a bucket with the one before it in the full
// series (not just the visible window), so scrolling never changes a glyph.
func renderDailyTrendGlyph(s styles, days []stats.DayStats, index int, metric dailyMetric) string {
	if index <= 0 || index >= len(days) {
		return s.Muted.Render("·")
	}
	current := dailyMetricValue(days[index], metric)
	previous := dailyMetricValue(days[index-1], metric)
	switch {
	case current > previous:
		return s.Success.Render("↑")
	case current < previous:
		return s.Danger.Render("↓")
	default:
		return s.Info.Render("→")
	}
}

func renderDailyDelta(current, previous stats.DayStats, metric dailyMetric) string {
	if metric == dailyMetricCost && (resolveCostStatus(current.CostStatus, current.CostProvenance) == stats.CostMissing || resolveCostStatus(previous.CostStatus, previous.CostProvenance) == stats.CostMissing) {
		return "Unknown"
	}
	delta := dailyMetricValue(current, metric) - dailyMetricValue(previous, metric)
	status := mergeCostStatus(resolveCostStatus(current.CostStatus, current.CostProvenance), resolveCostStatus(previous.CostStatus, previous.CostProvenance))
	switch {
	case delta > 0:
		return "↑ " + renderDailyMetricValueWithProvenance(metric, delta, status, nil, true)
	case delta < 0:
		return "↓ " + renderDailyMetricValueWithProvenance(metric, math.Abs(delta), status, nil, true)
	default:
		return "→ flat"
	}
}

func totalDayTokens(tokens stats.TokenStats) int64 {
	return totalTokenStats(tokens)
}
