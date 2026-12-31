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

// costGapShare is the share of requests without a price from which a total is
// marked as incomplete. Below it the gap would not change how the figure reads.
// The web applies the same threshold (COST_GAP_SHARE in web/src/lib/format.ts).
const costGapShare = 0.01

// costMark is what a cost figure has to disclose about itself. Where the money
// comes from and how much of the usage it covers are separate facts: a total
// can be an estimate, incomplete, both, or neither.
type costMark struct {
	missing  bool // nothing behind the figure has a price
	estimate bool // API-equivalent or approximate pricing, not billed spend
	partial  bool // enough requests have no price that the total falls short
}

func costMarkOf(flat stats.CostStatus, prov *stats.CostProvenance) costMark {
	status := resolveCostStatus(flat, prov)
	if status == stats.CostMissing {
		return costMark{missing: true}
	}
	mark := costMark{estimate: status.IsEstimate()}
	if prov != nil {
		mark.estimate = mark.estimate || prov.EstimatedCount > 0
		mark.partial = costGap(prov.ComputedCount+prov.ReportedCount, prov.MissingCount)
	}
	return mark
}

func costGap(priced, missing int64) bool {
	return missing > 0 && float64(missing) >= costGapShare*float64(priced+missing)
}

// or combines the marks of several figures, for a legend that covers them all.
func (m costMark) or(other costMark) costMark {
	return costMark{
		missing:  m.missing || other.missing,
		estimate: m.estimate || other.estimate,
		partial:  m.partial || other.partial,
	}
}

// text renders a cost with plain-text markers (no ANSI), safe to embed in
// strings that are later truncated rune-by-rune. The markers do not rely on
// colour, so they survive NO_COLOR:
//
//	~$x   estimate      $x+  incomplete      ? / Unknown  no price
func (m costMark) text(v float64, dense bool) string {
	if m.missing {
		if dense {
			return "?"
		}
		return "Unknown"
	}
	out := formatMoney(v)
	if m.estimate {
		out = "~" + out
	}
	if m.partial {
		out += "+"
	}
	return out
}

func (m costMark) render(s styles, v float64, dense bool) string {
	text := m.text(v, dense)
	switch {
	case m.missing:
		return s.CostUnknown.Render(text)
	case m.estimate:
		return s.CostApprox.Render(text)
	case m.partial:
		return s.CostPartial.Render(text)
	default:
		return text
	}
}

// formatMoneyProv renders a cost with its provenance markers. dense shortens an
// unknown cost to "?" for narrow columns.
func formatMoneyProv(s styles, v float64, flat stats.CostStatus, prov *stats.CostProvenance, dense bool) string {
	return costMarkOf(flat, prov).render(s, v, dense)
}

// plainCostProv is formatMoneyProv without styling.
func plainCostProv(v float64, flat stats.CostStatus, prov *stats.CostProvenance) string {
	return costMarkOf(flat, prov).text(v, false)
}

// costTally derives the mark of a total from the rows it adds up. A row with
// no price is left out of the money, so it makes the total incomplete rather
// than unknown.
type costTally struct {
	known            bool
	estimate         bool
	uncounted        bool // an unpriced row that does not say how many requests it has
	priced, unpriced int64
}

func (t *costTally) add(flat stats.CostStatus, prov *stats.CostProvenance) {
	mark := costMarkOf(flat, prov)
	t.known = t.known || !mark.missing
	t.estimate = t.estimate || mark.estimate
	if prov != nil {
		t.priced += prov.ComputedCount + prov.ReportedCount
		t.unpriced += prov.MissingCount
	}
	if mark.missing && (prov == nil || prov.MissingCount == 0) {
		t.uncounted = true
	}
}

func (t costTally) mark() costMark {
	if !t.known && (t.uncounted || t.unpriced > 0) {
		return costMark{missing: true}
	}
	return costMark{estimate: t.estimate, partial: t.uncounted || costGap(t.priced, t.unpriced)}
}

// avgTokenTotal sums the five per-unit averages, matching the web's getAvgTokenTotal.
func avgTokenTotal(a *stats.AvgTokenStats) float64 {
	if a == nil {
		return 0
	}
	return a.Input + a.Output + a.Reasoning + a.CacheRead + a.CacheWrite
}

// renderProvenanceLegend renders the one-line legend for whichever cost markers
// are visible in the view; it returns "" when every cost is plain.
func renderProvenanceLegend(s styles, width int, seen costMark) string {
	parts := make([]string, 0, 3)
	if seen.estimate {
		parts = append(parts, s.CostApprox.Render("~")+s.Muted.Render(" estimate, not billed spend"))
	}
	if seen.partial {
		parts = append(parts, s.CostPartial.Render("+")+s.Muted.Render(" some requests have no price"))
	}
	if seen.missing {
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
