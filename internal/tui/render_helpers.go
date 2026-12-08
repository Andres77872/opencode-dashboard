package tui

import (
	"fmt"
	"math"
	"strings"
	"time"

	lipgloss "charm.land/lipgloss/v2"

	"opencode-dashboard/internal/stats"
)

func joinLines(lines ...string) string {
	return strings.Join(lines, "\n")
}

func formatInt(v int64) string {
	neg := v < 0
	if neg {
		v = -v
	}
	parts := make([]string, 0, 4)
	for {
		if v < 1000 {
			parts = append(parts, fmt.Sprintf("%d", v))
			break
		}
		parts = append(parts, fmt.Sprintf("%03d", v%1000))
		v /= 1000
	}
	for i, j := 0, len(parts)-1; i < j; i, j = i+1, j-1 {
		parts[i], parts[j] = parts[j], parts[i]
	}
	result := strings.Join(parts, ",")
	if neg {
		return "-" + result
	}
	return result
}

func formatCompactInt(v int64) string {
	neg := v < 0
	if neg {
		v = -v
	}

	var out string
	switch {
	case v >= 1_000_000_000:
		out = trimCompactFloat(fmt.Sprintf("%.1fb", float64(v)/1_000_000_000))
	case v >= 1_000_000:
		out = trimCompactFloat(fmt.Sprintf("%.1fm", float64(v)/1_000_000))
	case v >= 1_000:
		out = trimCompactFloat(fmt.Sprintf("%.1fk", float64(v)/1_000))
	default:
		out = formatInt(v)
	}

	if neg {
		return "-" + out
	}
	return out
}

func formatMoney(v float64) string {
	return fmt.Sprintf("$%.2f", v)
}

// resolveCostStatus mirrors the web's getCostStatus: the flat status wins,
// falling back to the provenance status.
func resolveCostStatus(flat stats.CostStatus, prov *stats.CostProvenance) stats.CostStatus {
	if flat != "" {
		return flat
	}
	if prov != nil {
		return prov.Status
	}
	return ""
}

// formatMoneyProv renders a cost with a compact provenance marker, mirroring the
// web conventions:
//   - approximate / estimated_api_equivalent → "~$x" (amber)
//   - missing                                → "Unknown" (dim), or "?" when dense
//   - mixed                                  → "$x" (blue)
//   - reported / computed / unset            → "$x" (plain)
func formatMoneyProv(s styles, v float64, flat stats.CostStatus, prov *stats.CostProvenance, dense bool) string {
	switch resolveCostStatus(flat, prov) {
	case stats.CostMissing:
		if dense {
			return s.CostUnknown.Render("?")
		}
		return s.CostUnknown.Render("Unknown")
	case stats.CostApproximate, stats.CostEstimatedAPIEquivalent:
		return s.CostApprox.Render("~" + formatMoney(v))
	case stats.CostMixed:
		return s.CostMixed.Render(formatMoney(v))
	default:
		return formatMoney(v)
	}
}

// plainCostProv renders a cost with a plain-text provenance marker (no ANSI),
// safe to embed in strings that are later truncated rune-by-rune.
func plainCostProv(v float64, flat stats.CostStatus, prov *stats.CostProvenance) string {
	switch resolveCostStatus(flat, prov) {
	case stats.CostMissing:
		return "Unknown"
	case stats.CostApproximate, stats.CostEstimatedAPIEquivalent:
		return "~" + formatMoney(v)
	default:
		return formatMoney(v)
	}
}

// avgTokenTotal sums the five per-unit averages, matching the web's getAvgTokenTotal.
func avgTokenTotal(a *stats.AvgTokenStats) float64 {
	if a == nil {
		return 0
	}
	return a.Input + a.Output + a.Reasoning + a.CacheRead + a.CacheWrite
}

// isPlainCost reports whether a status needs no marker/legend (reported/computed/unset).
func isPlainCost(status stats.CostStatus) bool {
	switch status {
	case stats.CostApproximate, stats.CostEstimatedAPIEquivalent, stats.CostMixed, stats.CostMissing:
		return false
	default:
		return true
	}
}

// renderProvenanceLegend renders the one-line legend for whichever non-plain
// cost markers are visible in the view; it returns "" when every cost is plain.
func renderProvenanceLegend(s styles, width int, statuses ...stats.CostStatus) string {
	var approx, mixed, missing bool
	for _, st := range statuses {
		switch st {
		case stats.CostApproximate, stats.CostEstimatedAPIEquivalent:
			approx = true
		case stats.CostMixed:
			mixed = true
		case stats.CostMissing:
			missing = true
		}
	}
	parts := make([]string, 0, 3)
	if approx {
		parts = append(parts, s.CostApprox.Render("~")+s.Muted.Render(" estimate, not billed spend"))
	}
	if mixed {
		parts = append(parts, s.CostMixed.Render("●")+s.Muted.Render(" mixed"))
	}
	if missing {
		parts = append(parts, s.CostUnknown.Render("?")+s.Muted.Render(" unknown"))
	}
	if len(parts) == 0 {
		return ""
	}
	return clipLine(s.Muted.Render("cost: ")+strings.Join(parts, s.Muted.Render(" · ")), width)
}

// formatTokensCompact is the one-line token split shown under a token total.
func formatTokensCompact(tokens stats.TokenStats) string {
	return fmt.Sprintf("%s in • %s out • %s cache", formatCompactInt(tokens.Input), formatCompactInt(tokens.Output+tokens.Reasoning), formatCompactInt(tokens.Cache.Read+tokens.Cache.Write))
}

// mergeCostStatus is the provenance of a value derived from two costs (a
// day-over-day delta): alike statuses carry over, different ones are mixed.
func mergeCostStatus(a, b stats.CostStatus) stats.CostStatus {
	switch {
	case a == b || b == "":
		return a
	case a == "":
		return b
	default:
		return stats.CostMixed
	}
}

// totalTokenStats sums the five disjoint token buckets used by the API and web.
func totalTokenStats(tokens stats.TokenStats) int64 {
	return tokens.Input + tokens.Cache.Read + tokens.Cache.Write + tokens.Output + tokens.Reasoning
}

func asciiBar(value, maxValue float64, width int) string {
	if width < 1 || value <= 0 || maxValue <= 0 {
		return ""
	}
	filled := int(math.Round((value / maxValue) * float64(width)))
	filled = clamp(filled, 1, width)
	return strings.Repeat("█", filled)
}

// truncateWithEllipsis shortens s to width display columns, ending in "…" when
// it had to cut. It measures cells rather than runes, so wide (CJK) names and
// styled text are cut at the right column.
func truncateWithEllipsis(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= width {
		return s
	}
	if width == 1 {
		return "…"
	}
	return lipgloss.NewStyle().MaxWidth(width-1).Render(s) + "…"
}

func padRight(s string, width int) string {
	if width <= 0 {
		return ""
	}
	current := lipgloss.Width(s)
	if current >= width {
		return truncateWithEllipsis(s, width)
	}
	return s + strings.Repeat(" ", width-current)
}

func padLeft(s string, width int) string {
	if width <= 0 {
		return ""
	}
	current := lipgloss.Width(s)
	if current >= width {
		return truncateWithEllipsis(s, width)
	}
	return strings.Repeat(" ", width-current) + s
}

// metricCard renders a three-row stat card. Each row is cut to the card's
// interior so a long detail can never wrap and make one card taller than its
// neighbours.
func metricCard(s styles, title, value, detail string, width int) string {
	inner := max(width-4, 1) // border + horizontal padding
	content := []string{
		s.MetricLabel.Render(truncateWithEllipsis(title, inner)),
		s.MetricValue.Render(truncateWithEllipsis(value, inner)),
		s.Muted.Render(truncateWithEllipsis(detail, inner)),
	}
	return s.MetricCard.Width(width).Render(joinLines(content...))
}

func loadedLabel(t time.Time, loaded bool, now time.Time) string {
	if !loaded || t.IsZero() {
		return "never"
	}
	return relativeTime(t, now)
}

// relativeTime mirrors the web dashboard's formatRelativeTime so "updated"
// labels read the same in both front ends.
func relativeTime(t, now time.Time) string {
	seconds := int(math.Round(now.Sub(t).Seconds()))
	if seconds < 10 {
		return "just now"
	}
	if seconds < 60 {
		return fmt.Sprintf("%ds ago", seconds)
	}
	minutes := int(math.Round(float64(seconds) / 60))
	if minutes < 60 {
		return fmt.Sprintf("%dm ago", minutes)
	}
	hours := int(math.Round(float64(minutes) / 60))
	if hours < 24 {
		return fmt.Sprintf("%dh ago", hours)
	}
	return fmt.Sprintf("%dd ago", int(math.Round(float64(hours)/24)))
}

func clamp(v, minV, maxV int) int {
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}

func trimCompactFloat(s string) string {
	return strings.Replace(s, ".0", "", 1)
}

// progressBar renders a solid-colored progress bar using █ for filled (Accent color) and ░ for empty (Muted color).
// Returns empty muted dots if value <= 0 or maxValue <= 0 or width < 1.
func progressBar(s styles, value, maxValue float64, width int) string {
	if width < 1 || value <= 0 || maxValue <= 0 {
		return s.Muted.Render(strings.Repeat("░", width))
	}
	percentage := value / maxValue
	if percentage > 1.0 {
		percentage = 1.0
	}
	filled := int(math.Round(percentage * float64(width)))
	filled = clamp(filled, 0, width)
	empty := width - filled

	bar := s.Accent.Render(strings.Repeat("█", filled))
	if empty > 0 {
		bar += s.Muted.Render(strings.Repeat("░", empty))
	}
	return bar
}

// progressBarWithPercent renders a progress bar with percentage text appended.
// Subtracts 6 chars from width for percent text (e.g., " 50%").
func progressBarWithPercent(s styles, value, maxValue float64, width int) string {
	if width < 8 {
		// Not enough space for bar + percent
		percent := 0
		if maxValue > 0 && value > 0 {
			percent = int(math.Round((value / maxValue) * 100))
		}
		return s.Muted.Render(fmt.Sprintf("%3d%%", percent))
	}

	bar := progressBar(s, value, maxValue, width-6)
	percent := int(math.Round((value / maxValue) * 100))
	if percent > 100 {
		percent = 100
	}
	return bar + " " + s.Muted.Render(fmt.Sprintf("%3d%%", percent))
}

// Tool reliability follows the web dashboard (web/src/views/tools-view.tsx):
// rates are taken over runs with a recorded result, succeeded or failed. A run
// without one counts neither for nor against the tool.
const (
	toolMinRunsForRate = 5   // finished runs before an error rate means much
	toolHighErrorRate  = 0.1 // failures over finished runs
)

type toolHealth int

const (
	toolNoResults  toolHealth = iota // nothing finished yet
	toolClean                        // no failures
	toolSomeErrors                   // failures, below the high-rate bar
	toolHighErrors                   // a high share of finished runs failed
)

func toolHealthOf(successes, failures int64) toolHealth {
	finished := successes + failures
	switch {
	case finished <= 0:
		return toolNoResults
	case failures <= 0:
		return toolClean
	case finished >= toolMinRunsForRate && float64(failures)/float64(finished) >= toolHighErrorRate:
		return toolHighErrors
	default:
		return toolSomeErrors
	}
}

// formatToolRate is successes over finished runs as a percentage, or "--"
// when nothing has finished. It never rounds a tool with failures up to 100%.
func formatToolRate(successes, failures int64) string {
	finished := successes + failures
	if finished <= 0 {
		return "--"
	}
	percent := float64(successes) / float64(finished) * 100
	switch {
	case percent >= 100:
		return "100%"
	case percent > 99.9:
		return "99.9%"
	case percent > 0 && percent < 0.1:
		return "<0.1%"
	case percent == math.Trunc(percent):
		return fmt.Sprintf("%.0f%%", percent)
	default:
		return fmt.Sprintf("%.1f%%", percent)
	}
}

// renderToolRate colours the success rate by the tool's health.
func renderToolRate(s styles, successes, failures int64) string {
	text := formatToolRate(successes, failures)
	switch toolHealthOf(successes, failures) {
	case toolHighErrors:
		return s.Danger.Render(text)
	case toolSomeErrors:
		return s.Warn.Render(text)
	case toolNoResults:
		return s.Muted.Render(text)
	default:
		return text
	}
}

// renderToolStatus is the tool's health as a short badge.
func renderToolStatus(s styles, successes, failures int64) string {
	switch toolHealthOf(successes, failures) {
	case toolClean:
		return s.Success.Bold(true).Render("OK")
	case toolSomeErrors:
		return s.Warn.Bold(true).Render("WARN")
	case toolHighErrors:
		return s.Danger.Bold(true).Render("HIGH")
	default:
		return s.Muted.Render("--")
	}
}

// compactMetricCard renders a one-row stat card: "■ Title VALUE  detail".
// Returns empty string if width < 20 (not enough room for meaningful display).
// The detail is dropped first, then the value is cut, so the card never wraps.
func compactMetricCard(s styles, title, value, detail string, width int) string {
	if width < 20 {
		return ""
	}
	inner := width - 4 // border + horizontal padding
	label := "■ " + title
	valueRoom := max(inner-lipgloss.Width(label)-1, 1)
	content := s.MetricLabel.Render(label) + " " + s.MetricValue.Render(truncateWithEllipsis(value, valueRoom))
	if detail != "" {
		remaining := inner - lipgloss.Width(content) - 2
		if remaining > 4 {
			content += "  " + s.Muted.Render(truncateWithEllipsis(detail, remaining))
		}
	}
	return s.MetricCard.Width(width).Render(clipLine(content, inner))
}
