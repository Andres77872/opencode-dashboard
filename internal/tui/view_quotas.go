package tui

import (
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"
	"unicode"

	lipgloss "charm.land/lipgloss/v2"

	"opencode-dashboard/internal/quota"
)

// The quota views mirror the web dashboard's quota cards (web/src/lib/quotas.ts
// and components/quotas): same window labels, same countdown wording, same
// traffic-light thresholds, fed by the same GET /api/v1/quotas service. Keep
// the two in step when either changes.

// quotaState is the last quota response and where the Quotas tab is scrolled.
type quotaState struct {
	resp    quota.Response
	loaded  bool
	loading bool
	scroll  int
}

const (
	quotaDangerPercent  = 90
	quotaWarningPercent = 70
	quotaBarMaxWidth    = 40
	quotaHelpMaxRows    = 8
)

var quotaLimitSuffix = regexp.MustCompile(`(?i)\s+limit$`)

// quotaWindowLabel names a window from its real duration, so a MiniMax 4-hour
// interval reads "4h" even though its id is "5h".
func quotaWindowLabel(w quota.Window) string {
	if label := strings.TrimSpace(w.Label); label != "" {
		label = quotaLimitSuffix.ReplaceAllString(label, "")
		switch strings.ToLower(label) {
		case "weekly":
			return "week"
		case "monthly":
			return "month"
		}
		return label
	}
	minutes := w.WindowMinutes
	switch {
	case minutes <= 0:
		if w.ID == "weekly" {
			return "week"
		}
		return w.ID
	case minutes%10080 == 0:
		if minutes == 10080 {
			return "week"
		}
		return fmt.Sprintf("%dw", minutes/10080)
	case minutes%1440 == 0:
		return fmt.Sprintf("%dd", minutes/1440)
	case minutes%60 == 0:
		return fmt.Sprintf("%dh", minutes/60)
	default:
		return fmt.Sprintf("%dm", minutes)
	}
}

// quotaResetCountdown is the compact time until a reset epoch: "2h 10m",
// "5d 4h", or "resets now" once it has passed.
func quotaResetCountdown(resetsAtSec int64, now time.Time) string {
	remaining := time.Unix(resetsAtSec, 0).Sub(now)
	if remaining <= 0 {
		return "resets now"
	}
	totalMinutes := int64(math.Ceil(remaining.Minutes()))
	days := totalMinutes / 1440
	hours := (totalMinutes % 1440) / 60
	minutes := totalMinutes % 60
	switch {
	case days > 0 && hours > 0:
		return fmt.Sprintf("%dd %dh", days, hours)
	case days > 0:
		return fmt.Sprintf("%dd", days)
	case hours > 0 && minutes > 0:
		return fmt.Sprintf("%dh %dm", hours, minutes)
	case hours > 0:
		return fmt.Sprintf("%dh", hours)
	default:
		return fmt.Sprintf("%dm", minutes)
	}
}

// quotaResetLabel is the full reset copy, avoiding "resets in resets now".
func quotaResetLabel(w quota.Window, now time.Time) string {
	if w.ResetsAt <= 0 {
		return "No reset time"
	}
	countdown := quotaResetCountdown(w.ResetsAt, now)
	if countdown == "resets now" {
		return "Resets now"
	}
	return "Resets in " + countdown
}

// quotaResetLapsed reports whether a window has reset since its percentage was
// read. That percentage describes the window that ended, not the current one,
// so it must not be shown as today's usage.
func quotaResetLapsed(q quota.ProviderQuota, w quota.Window, now time.Time) bool {
	if w.ResetsAt <= 0 || now.Before(time.Unix(w.ResetsAt, 0)) {
		return false
	}
	return q.AsOfMS < w.ResetsAt*1000
}

// quotaLapsedLabel replaces the reset countdown of such a window.
const quotaLapsedLabel = "Reset, no new data"

// clampPercent keeps a provider-reported percentage in the drawable 0..100
// range (providers may report above 100, below 0, or NaN).
func clampPercent(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Min(100, math.Max(0, v))
}

// quotaToneStyle is the traffic light for a used percentage.
func quotaToneStyle(s styles, usedPercent float64) lipgloss.Style {
	switch {
	case usedPercent >= quotaDangerPercent:
		return s.Danger
	case usedPercent >= quotaWarningPercent:
		return s.Warn
	default:
		return s.Success
	}
}

// formatQuotaCurrency formats Kimi Code extra-usage amounts held in cents.
func formatQuotaCurrency(cents int64, currency string) string {
	amount := fmt.Sprintf("%.2f", float64(cents)/100)
	code := strings.ToUpper(strings.TrimSpace(currency))
	switch code {
	case "USD":
		return "$" + amount
	case "CNY":
		return "¥" + amount
	case "":
		return amount + " USD"
	default:
		return amount + " " + code
	}
}

// sentenceCase upper-cases the first letter of provider strings that arrive
// lower-case ("pro").
func sentenceCase(text string) string {
	runes := []rune(strings.TrimSpace(text))
	if len(runes) == 0 {
		return ""
	}
	runes[0] = unicode.ToUpper(runes[0])
	return string(runes)
}

var quotaProviderLabels = map[string]string{
	quota.ProviderCodex:   "Codex",
	quota.ProviderClaude:  "Claude Code",
	quota.ProviderKimi:    "Kimi Code",
	quota.ProviderMiniMax: "MiniMax",
}

func quotaProviderLabel(q quota.ProviderQuota) string {
	if label := strings.TrimSpace(q.Label); label != "" {
		return oneLine(label)
	}
	if label, ok := quotaProviderLabels[q.Provider]; ok {
		return label
	}
	return q.Provider
}

// quotaBusiestWindow returns the provider's most-used window: the one a
// monitor cares about, because it is the limit that will bite first. Windows
// that reset after they were read do not compete: their usage is unknown.
func quotaBusiestWindow(q quota.ProviderQuota, now time.Time) (quota.Window, bool) {
	if q.Status == quota.StatusUnavailable {
		return quota.Window{}, false
	}
	var best quota.Window
	found := false
	for _, w := range q.Windows {
		if quotaResetLapsed(q, w, now) {
			continue
		}
		if !found || clampPercent(w.UsedPercent) > clampPercent(best.UsedPercent) {
			best, found = w, true
		}
	}
	return best, found
}

// quotaNow is the clock for reset countdowns: the moment the response was
// fetched, exactly as the web cards use fetched_at_ms.
func quotaNow(resp quota.Response, fallback time.Time) time.Time {
	if resp.FetchedAtMS > 0 {
		return time.UnixMilli(resp.FetchedAtMS)
	}
	return fallback
}

func quotaBadge(s styles, q quota.ProviderQuota) string {
	switch q.Status {
	case quota.StatusOK:
		return s.Success.Render("● Live")
	case quota.StatusStale:
		return s.Warn.Render("◐ Stale")
	default:
		if strings.TrimSpace(q.Help) != "" {
			return s.Muted.Render("○ Not set up")
		}
		return s.Muted.Render("○ Unavailable")
	}
}

func quotaFreshness(q quota.ProviderQuota, now time.Time) string {
	if q.AsOfMS <= 0 {
		return "Update time unknown"
	}
	return "Updated " + relativeTime(time.UnixMilli(q.AsOfMS), now)
}

// renderQuotaProvider renders one provider block: a head row with plan and
// freshness, then one bar per window, or the reason and setup help when the
// provider has nothing to report.
func renderQuotaProvider(s styles, width int, q quota.ProviderQuota, labelWidth int, countdownNow, now time.Time) []string {
	left := s.MetricValue.Render(quotaProviderLabel(q))
	if plan := sentenceCase(oneLine(q.Plan)); plan != "" {
		left += s.Muted.Render(" · " + plan)
	}
	right := quotaBadge(s, q)
	if q.Status != quota.StatusUnavailable {
		right += s.Muted.Render(" · " + quotaFreshness(q, now))
	}
	head := left
	if gap := width - lipgloss.Width(left) - lipgloss.Width(right); gap >= 2 {
		head = left + strings.Repeat(" ", gap) + right
	} else {
		head = left + "  " + quotaBadge(s, q)
	}
	lines := []string{clipLine(head, width)}

	if q.Status == quota.StatusUnavailable {
		reason := strings.TrimSpace(oneLine(q.Reason))
		if reason == "" {
			reason = "No quota data is available for this provider."
		}
		for _, row := range wrapWords(reason, width-2, 2) {
			lines = append(lines, s.Muted.Render("  "+row))
		}
		// Setup help carries the command to run, so it wraps instead of
		// being cut mid-command (the tab scrolls when that makes it long).
		for _, row := range wrapWords(oneLine(q.Help), width-2, quotaHelpMaxRows) {
			lines = append(lines, s.Info.Render("  "+row))
		}
		return lines
	}

	if q.Status == quota.StatusStale {
		note := "may be out of date; it updates while the CLI runs"
		if reason := strings.TrimSpace(oneLine(q.Reason)); reason != "" {
			note += " (" + reason + ")"
		}
		lines = append(lines, s.Warn.Render("  "+truncateWithEllipsis(note, width-2)))
	}

	if len(q.Windows) == 0 {
		lines = append(lines, s.Muted.Render("  No usage windows reported."))
	}
	// Row: 2 indent + label + 1 + bar + 1 + "100%" + 2 + reset text.
	const percentWidth, resetWidth = 4, 18
	barWidth := min(width-2-labelWidth-1-1-percentWidth-2-resetWidth, quotaBarMaxWidth)
	showReset := true
	if barWidth < 8 {
		showReset = false
		barWidth = clamp(width-2-labelWidth-1-1-percentWidth, 4, quotaBarMaxWidth)
	}
	for _, w := range q.Windows {
		if quotaResetLapsed(q, w, countdownNow) {
			row := "  " + s.Text.Render(padRight(quotaWindowLabel(w), labelWidth)) + " " +
				s.Muted.Render(strings.Repeat("░", barWidth)+" "+padLeft("–", percentWidth)+"  "+quotaLapsedLabel)
			lines = append(lines, clipLine(row, width))
			continue
		}
		used := clampPercent(w.UsedPercent)
		tone := quotaToneStyle(s, used)
		filled := clamp(int(math.Round(used/100*float64(barWidth))), 0, barWidth)
		if used > 0 && filled == 0 {
			filled = 1
		}
		bar := tone.Render(strings.Repeat("█", filled)) + s.Muted.Render(strings.Repeat("░", barWidth-filled))
		row := "  " + s.Text.Render(padRight(quotaWindowLabel(w), labelWidth)) + " " + bar + " " +
			tone.Bold(true).Render(padLeft(fmt.Sprintf("%.0f%%", used), percentWidth))
		if showReset {
			row += "  " + s.Muted.Render(quotaResetLabel(w, countdownNow))
		}
		lines = append(lines, clipLine(row, width))
	}

	if extra := q.ExtraUsage; extra != nil {
		limit := "none"
		if extra.MonthlyChargeLimitEnabled && extra.MonthlyChargeLimitCents > 0 {
			limit = formatQuotaCurrency(extra.MonthlyChargeLimitCents, extra.Currency)
		}
		text := fmt.Sprintf("Extra usage  %s balance · Used this month: %s · Monthly limit: %s",
			formatQuotaCurrency(extra.BalanceCents, extra.Currency),
			formatQuotaCurrency(extra.MonthlyUsedCents, extra.Currency),
			limit)
		lines = append(lines, s.Muted.Render("  "+truncateWithEllipsis(text, width-2)))
	}
	return lines
}

// quotaProviderLines renders every provider block, separated by blank rows.
func quotaProviderLines(s styles, width int, resp quota.Response, now time.Time) []string {
	labelWidth := 4
	for _, q := range resp.Providers {
		for _, w := range q.Windows {
			labelWidth = max(labelWidth, lipgloss.Width(quotaWindowLabel(w)))
		}
	}
	labelWidth = min(labelWidth, 12)
	countdownNow := quotaNow(resp, now)

	var lines []string
	for i, q := range resp.Providers {
		if i > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, renderQuotaProvider(s, width, q, labelWidth, countdownNow, now)...)
	}
	return lines
}

// quotaHeadRows is the height of the tab's heading: title, subtitle and a
// spacer, or just the title when rows are scarce.
func quotaHeadRows(height int) int {
	if height >= 6 {
		return 3
	}
	return clamp(height-1, 0, 1)
}

// quotaBodyRows is the number of rows left for provider blocks.
func quotaBodyRows(height int) int {
	return max(height-quotaHeadRows(height), 1)
}

// quotaVisibleRows is how many of total provider rows are on screen at once.
// When they do not all fit, one row goes to the position hint.
func quotaVisibleRows(height, total int) int {
	rows := quotaBodyRows(height)
	if total <= rows {
		return total
	}
	return max(rows-1, 1)
}

// quotaScrollMax is how far the Quotas tab can scroll at this size.
func quotaScrollMax(s styles, width, height int, state quotaState, now time.Time) int {
	if !state.loaded {
		return 0
	}
	total := len(quotaProviderLines(s, width, state.resp, now))
	return max(total-quotaVisibleRows(height, total), 0)
}

// renderQuotas renders the Quotas tab: live subscription usage per provider.
// hasProvider is false when the session was started without a quota service.
// It never returns more than height rows.
func renderQuotas(s styles, width, height int, state quotaState, hasProvider bool, now time.Time) []string {
	head := []string{
		s.PanelTitle.Render("Quotas"),
		s.Muted.Render(truncateWithEllipsis("Subscription usage — not affected by the time range", width)),
		"",
	}
	rows := quotaHeadRows(height)
	lines := head[:rows:rows]
	message := func(rows ...string) []string {
		for _, row := range rows {
			lines = append(lines, s.Muted.Render(truncateWithEllipsis(row, width)))
		}
		return lines[:min(len(lines), max(height, 1))]
	}
	switch {
	case !hasProvider:
		return message("Quotas are unavailable: this session has no quota service.")
	case !state.loaded && state.loading:
		return message("Loading quotas…")
	case !state.loaded:
		return message("Quotas have not loaded yet. Press r to refresh.")
	case len(state.resp.Providers) == 0:
		return message(
			"No provider quotas to show.",
			"They appear for enabled sources with subscription limits (Codex, Claude Code, Kimi Code)",
			"and for MiniMax once it is configured. Manage sources in the web dashboard.",
		)
	}

	body := quotaProviderLines(s, width, state.resp, now)
	visible := quotaVisibleRows(height, len(body))
	if visible == len(body) {
		return append(lines, body...)
	}
	start := clamp(state.scroll, 0, len(body)-visible)
	end := start + visible
	lines = append(lines, body[start:end]...)
	if quotaBodyRows(height) > visible {
		hint := fmt.Sprintf("rows %d-%d of %d • j/k scroll", start+1, end, len(body))
		lines = append(lines, s.Muted.Render(truncateWithEllipsis(hint, width)))
	}
	return lines
}

// renderQuotaStrip is the Overview's quota summary: the busiest window of each
// provider on one or two rows. It returns nil when the session has no quota
// service, so the Overview simply omits the strip.
func renderQuotaStrip(s styles, width int, state quotaState, hasProvider bool) []string {
	if !hasProvider {
		return nil
	}
	title := s.PanelTitle.Render("Quotas")
	if !state.loaded {
		return []string{title + s.Muted.Render("  loading…")}
	}

	// Without a fetch time nothing counts as lapsed; the service always sets it.
	now := quotaNow(state.resp, time.Time{})
	chunks := make([]string, 0, len(state.resp.Providers))
	for _, q := range state.resp.Providers {
		w, ok := quotaBusiestWindow(q, now)
		if !ok {
			if q.Status != quota.StatusUnavailable && len(q.Windows) > 0 {
				chunks = append(chunks, s.Text.Render(quotaProviderLabel(q))+s.Muted.Render(" "+quotaWindowLabel(q.Windows[0])+" reset"))
			}
			continue
		}
		used := clampPercent(w.UsedPercent)
		chunk := s.Text.Render(quotaProviderLabel(q)) + " " +
			s.Muted.Render(quotaWindowLabel(w)) + " " +
			quotaToneStyle(s, used).Bold(true).Render(fmt.Sprintf("%.0f%%", used))
		if q.Status == quota.StatusStale {
			chunk += s.Muted.Render(" stale")
		}
		chunks = append(chunks, chunk)
	}
	if len(chunks) == 0 {
		return []string{title + s.Muted.Render("  no live limits — see tab 7 for setup")}
	}

	// Greedy wrap onto at most two rows. Providers that do not fit are counted
	// in a "+N more" note; a provider is shown whole or not at all.
	const maxRows = 2
	const sepText = "  ·  "
	prefix := lipgloss.Width("Quotas") + 2
	rowWidth := func(row []string) int {
		w := prefix
		for i, chunk := range row {
			if i > 0 {
				w += lipgloss.Width(sepText)
			}
			w += lipgloss.Width(chunk)
		}
		return w
	}
	rows := [][]string{nil}
	shown := 0
	for _, chunk := range chunks {
		last := len(rows) - 1
		if len(rows[last]) == 0 || rowWidth(rows[last])+lipgloss.Width(sepText)+lipgloss.Width(chunk) <= width {
			rows[last] = append(rows[last], chunk)
			shown++
			continue
		}
		if len(rows) == maxRows {
			break
		}
		rows = append(rows, []string{chunk})
		shown++
	}

	more := ""
	if rest := len(chunks) - shown; rest > 0 {
		last := len(rows) - 1
		for {
			more = fmt.Sprintf("  +%d more", rest)
			if rowWidth(rows[last])+lipgloss.Width(more) <= width || len(rows[last]) <= 1 {
				break
			}
			rows[last] = rows[last][:len(rows[last])-1]
			rest++
		}
		if rowWidth(rows[last])+lipgloss.Width(more) > width {
			more = fmt.Sprintf(" +%d", rest)
		}
	}

	out := make([]string, 0, len(rows))
	sep := s.Muted.Render(sepText)
	for i, row := range rows {
		line := strings.Repeat(" ", prefix)
		if i == 0 {
			line = title + "  "
		}
		line += strings.Join(row, sep)
		if i == len(rows)-1 && more != "" {
			line = clipLine(line, max(width-lipgloss.Width(more), 1)) + s.Muted.Render(more)
		}
		out = append(out, clipLine(line, width))
	}
	return out
}
