package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"opencode-dashboard/internal/quota"
	"opencode-dashboard/internal/source"
)

// These mirror the cases in web/src/lib/quotas.ts; the two front ends must
// label a window, count down to a reset, and colour a percentage identically.

func TestQuotaWindowLabelMatchesTheWeb(t *testing.T) {
	tests := []struct {
		window quota.Window
		want   string
	}{
		{quota.Window{ID: "5h", WindowMinutes: 300}, "5h"},
		{quota.Window{ID: "5h", WindowMinutes: 240}, "4h"}, // MiniMax: the id lies, the duration does not
		{quota.Window{ID: "weekly", WindowMinutes: 10080}, "week"},
		{quota.Window{ID: "x", WindowMinutes: 20160}, "2w"},
		{quota.Window{ID: "x", WindowMinutes: 4320}, "3d"},
		{quota.Window{ID: "x", WindowMinutes: 90}, "90m"},
		{quota.Window{ID: "weekly"}, "week"},
		{quota.Window{ID: "session"}, "session"},
		{quota.Window{ID: "x", Label: "5h limit", WindowMinutes: 10080}, "5h"},
		{quota.Window{ID: "x", Label: "  Opus Limit "}, "Opus"},
		{quota.Window{ID: "x", Label: "Weekly"}, "week"},
		{quota.Window{ID: "x", Label: "monthly limit"}, "month"},
	}
	for _, tt := range tests {
		if got := quotaWindowLabel(tt.window); got != tt.want {
			t.Errorf("quotaWindowLabel(%+v) = %q, want %q", tt.window, got, tt.want)
		}
	}
}

func TestQuotaResetCountdownMatchesTheWeb(t *testing.T) {
	tests := []struct {
		in   time.Duration
		want string
	}{
		{-time.Second, "resets now"},
		{0, "resets now"},
		{30 * time.Second, "1m"}, // rounds up to whole minutes
		{45 * time.Minute, "45m"},
		{2 * time.Hour, "2h"},
		{2*time.Hour + 10*time.Minute, "2h 10m"},
		{24 * time.Hour, "1d"},
		{5*24*time.Hour + 4*time.Hour + 30*time.Minute, "5d 4h"},
	}
	for _, tt := range tests {
		if got := quotaResetCountdown(testNow.Add(tt.in).Unix(), testNow); got != tt.want {
			t.Errorf("quotaResetCountdown(+%s) = %q, want %q", tt.in, got, tt.want)
		}
	}

	if got := quotaResetLabel(quota.Window{ResetsAt: testNow.Add(2 * time.Hour).Unix()}, testNow); got != "Resets in 2h" {
		t.Errorf("reset label = %q", got)
	}
	if got := quotaResetLabel(quota.Window{ResetsAt: testNow.Add(-time.Hour).Unix()}, testNow); got != "Resets now" {
		t.Errorf("past reset label = %q, want no \"resets in resets now\"", got)
	}
	if got := quotaResetLabel(quota.Window{}, testNow); got != "No reset time" {
		t.Errorf("missing reset label = %q", got)
	}
}

func TestQuotaToneThresholdsMatchTheWeb(t *testing.T) {
	s := newStyles()
	tone := func(v float64) string { return quotaToneStyle(s, v).Render("x") }
	ok, warn, danger := s.Success.Render("x"), s.Warn.Render("x"), s.Danger.Render("x")
	if ok == warn || warn == danger || ok == danger {
		t.Fatal("the three quota tones must be visually distinct")
	}
	for value, want := range map[float64]string{0: ok, 69.9: ok, 70: warn, 89.9: warn, 90: danger, 100: danger, 250: danger} {
		if tone(value) != want {
			t.Errorf("tone for %.1f%% is wrong", value)
		}
	}
}

func TestClampPercentAndCurrency(t *testing.T) {
	nan := 0.0
	nan = nan / nan
	for in, want := range map[float64]float64{-5: 0, 0: 0, 42.4: 42.4, 100: 100, 180: 100} {
		if got := clampPercent(in); got != want {
			t.Errorf("clampPercent(%v) = %v, want %v", in, got, want)
		}
	}
	if got := clampPercent(nan); got != 0 {
		t.Errorf("clampPercent(NaN) = %v, want 0", got)
	}

	currency := []struct {
		cents int64
		code  string
		want  string
	}{
		{1234, "USD", "$12.34"}, {1234, " usd ", "$12.34"}, {500, "CNY", "¥5.00"},
		{999, "eur", "9.99 EUR"}, {0, "", "0.00 USD"},
	}
	for _, tt := range currency {
		if got := formatQuotaCurrency(tt.cents, tt.code); got != tt.want {
			t.Errorf("formatQuotaCurrency(%d, %q) = %q, want %q", tt.cents, tt.code, got, tt.want)
		}
	}
}

func TestQuotasTabRendersEveryProviderState(t *testing.T) {
	state := quotaState{resp: sampleQuotas(), loaded: true}
	lines := renderQuotas(newStyles(), 100, 40, state, true, testNow)
	assertRowsFit(t, "quotas", lines, 100, 40)
	text := plainLines(lines)
	blocks := strings.Split(text, "\n\n")
	block := func(name string) string {
		for _, b := range blocks {
			if strings.HasPrefix(b, name) {
				return b
			}
		}
		t.Fatalf("no %s block in:\n%s", name, text)
		return ""
	}

	assertContains(t, text, "Quotas", "Subscription usage — not affected by the time range")

	// Live: plan in sentence case, freshness, a bar per window with its reset.
	codex := block("Codex")
	assertContains(t, codex, "Codex · Pro", "● Live · Updated 30s ago", "5h ", " 42%  Resets in 2h 10m", "week ", " 95%  Resets in 4d 4h")
	assertNotContains(t, codex, "may be out of date")

	// Stale: flagged, explained with the service's reason. The window reset
	// after it was read, so its old 71% is not shown as current usage; the
	// " limit" suffix is dropped from the label.
	claude := block("Claude Code")
	assertContains(t, claude, "Claude Code · Max", "◐ Stale · Updated 3h ago",
		"may be out of date; it updates while the CLI runs (snapshot is 3h old)", "   –  Reset, no new data")
	assertNotContains(t, claude, "5h limit", "71%", "Resets now", "█")

	// Extra usage (Kimi Code) and a window without a reset time.
	kimi := block("Kimi Code")
	assertContains(t, kimi, "● Live · Updated just now", "  3%  No reset time",
		"Extra usage  $12.34 balance · Used this month: $2.50 · Monthly limit: $50.00")

	// Unavailable with setup help: "Not set up", the reason, and the help in
	// full (it carries the command to run).
	minimax := block("MiniMax")
	assertContains(t, minimax, "○ Not set up", "no MiniMax API key configured", `"opencode auth login"`, "then refresh quotas.")
	assertNotContains(t, minimax, "Updated", "█", "…")
}

func TestQuotasTabUnavailableWithoutHelp(t *testing.T) {
	state := quotaState{loaded: true, resp: quota.Response{Providers: []quota.ProviderQuota{
		{Provider: quota.ProviderCodex, Status: quota.StatusUnavailable},
		{Provider: "someday", Status: quota.StatusOK, ExtraUsage: &quota.ExtraUsage{BalanceCents: 100, Currency: "CNY"}},
	}}}
	text := plainLines(renderQuotas(newStyles(), 100, 30, state, true, testNow))
	// The label falls back to the provider's known name, then to its id.
	assertContains(t, text, "Codex", "○ Unavailable", "No quota data is available for this provider.",
		"someday", "● Live · Update time unknown", "No usage windows reported.",
		"Extra usage  ¥1.00 balance · Used this month: ¥0.00 · Monthly limit: none")
}

func TestQuotasTabBarsAreClampedAndToned(t *testing.T) {
	state := quotaState{loaded: true, resp: quota.Response{FetchedAtMS: testNow.UnixMilli(), Providers: []quota.ProviderQuota{{
		Provider: quota.ProviderCodex, Status: quota.StatusOK,
		Windows: []quota.Window{
			{ID: "over", UsedPercent: 180, WindowMinutes: 60},
			{ID: "under", UsedPercent: -4, WindowMinutes: 120},
			{ID: "trace", UsedPercent: 0.4, WindowMinutes: 180},
		},
	}}}}
	text := plainLines(renderQuotas(newStyles(), 100, 30, state, true, testNow))
	assertContains(t, text, "1h   "+strings.Repeat("█", quotaBarMaxWidth)+" 100%", "2h   "+strings.Repeat("░", quotaBarMaxWidth)+"   0%",
		// Any real usage shows at least one filled cell.
		"3h   █"+strings.Repeat("░", quotaBarMaxWidth-1)+"   0%")
}

func TestQuotasTabEmptyStates(t *testing.T) {
	s := newStyles()
	// No quota service at all (nil provider in tui.Options).
	none := plainLines(renderQuotas(s, 100, 30, quotaState{}, false, testNow))
	assertContains(t, none, "Quotas", "Quotas are unavailable: this session has no quota service.")

	assertContains(t, plainLines(renderQuotas(s, 100, 30, quotaState{loading: true}, true, testNow)), "Loading quotas…")
	assertContains(t, plainLines(renderQuotas(s, 100, 30, quotaState{}, true, testNow)), "Press r to refresh.")
	assertContains(t, plainLines(renderQuotas(s, 100, 30, quotaState{loaded: true}, true, testNow)),
		"No provider quotas to show.", "Codex, Claude Code, Kimi Code", "MiniMax")
}

func TestQuotasTabFitsAndScrolls(t *testing.T) {
	s := newStyles()
	state := quotaState{resp: sampleQuotas(), loaded: true}
	for _, width := range []int{54, 74, 94, 134, 194} {
		for height := 1; height <= 40; height++ {
			assertRowsFit(t, fmt.Sprintf("quotas %dx%d", width, height), renderQuotas(s, width, height, state, true, testNow), width, height)
		}
	}

	// Too short for every provider: a position hint appears and j/k scroll.
	m := newTestModel(80, 16)
	m.activeTab = tabQuotas
	top := plain(m.render())
	assertContains(t, top, "Codex · Pro", "rows 1-", "j/k scroll")
	assertNotContains(t, top, "MiniMax")

	limit := m.quotaScrollLimit()
	if limit <= 0 {
		t.Fatalf("scroll limit = %d, want a scrollable tab", limit)
	}
	press(t, m, "G")
	if m.quotas.scroll != limit {
		t.Errorf("G scrolled to %d, want %d", m.quotas.scroll, limit)
	}
	bottom := plain(m.render())
	assertContains(t, bottom, "MiniMax", "then refresh quotas.")
	assertNotContains(t, bottom, "Codex · Pro")
	press(t, m, "j", "j")
	if m.quotas.scroll != limit {
		t.Errorf("scrolled past the end: %d > %d", m.quotas.scroll, limit)
	}
	press(t, m, "g", "k")
	if m.quotas.scroll != 0 {
		t.Errorf("scrolled above the top: %d", m.quotas.scroll)
	}

	// Growing the terminal pulls a stale scroll position back in range.
	m.quotas.scroll = limit
	m.Update(windowSize(200, 60))
	if m.quotas.scroll != 0 {
		t.Errorf("scroll = %d after the tab stopped needing it", m.quotas.scroll)
	}
}

func TestQuotasNarrowTerminalsDropTheResetTextNotTheBar(t *testing.T) {
	state := quotaState{resp: sampleQuotas(), loaded: true}
	narrow := plainLines(renderQuotas(newStyles(), 34, 40, state, true, testNow))
	assertContains(t, narrow, "█", " 42%", " 95%")
	assertNotContains(t, narrow, "Resets in")
}

// Claude's weekly window on 2026-12-31: read at 100% on the 28th, reset on the
// 29th at 20:00 UTC, nothing read since. It showed as 100% used, in red.
func TestQuotaReadBeforeItsResetIsNotCurrentUsage(t *testing.T) {
	reset := time.Date(2026, 12, 29, 20, 0, 0, 0, time.UTC)
	window := quota.Window{ID: "weekly", UsedPercent: 100, WindowMinutes: 10080, ResetsAt: reset.Unix()}
	claude := quota.ProviderQuota{Provider: quota.ProviderClaude, Status: quota.StatusStale, AsOfMS: reset.Add(-35 * time.Hour).UnixMilli(), Windows: []quota.Window{window}}

	if quotaResetLapsed(claude, window, reset.Add(-time.Minute)) {
		t.Error("the reading still holds before the reset")
	}
	if !quotaResetLapsed(claude, window, reset.Add(40*time.Hour)) {
		t.Error("the reading describes the window that ended")
	}
	if _, ok := quotaBusiestWindow(claude, reset.Add(40*time.Hour)); ok {
		t.Error("a lapsed window must not count as the busiest")
	}
	// A reading taken after that reset is current, whatever its timestamp says.
	claude.AsOfMS = reset.Add(time.Minute).UnixMilli()
	if quotaResetLapsed(claude, window, reset.Add(2*time.Minute)) {
		t.Error("a reading newer than the reset is current")
	}
	// Without a reset time there is nothing to compare against.
	if quotaResetLapsed(claude, quota.Window{UsedPercent: 40}, reset) {
		t.Error("a window without a reset time never lapses")
	}
}

func TestOverviewQuotaStripShowsTheBusiestWindowPerProvider(t *testing.T) {
	s := newStyles()
	state := quotaState{resp: sampleQuotas(), loaded: true}
	strip := renderQuotaStrip(s, 134, state, true)
	if len(strip) != 1 {
		t.Fatalf("strip = %d rows at 134 columns, want 1:\n%s", len(strip), plainLines(strip))
	}
	text := plainLines(strip)
	// Codex: week (95%) beats 5h (42%). A provider whose only window reset after
	// it was read has no current figure. Providers with nothing to report
	// (MiniMax, not set up) stay out of the summary.
	assertContains(t, text, "Quotas", "Codex week 95%", "Claude Code 5h reset", "Kimi Code week 3%")
	assertNotContains(t, text, "42%", "71%", "MiniMax")

	// The narrowest content area (a 60-column terminal) wraps onto a second
	// row, never wider than the view.
	wrapped := renderQuotaStrip(s, minWidth-6, state, true)
	assertRowsFit(t, "narrow strip", wrapped, minWidth-6, 2)
	if len(wrapped) != 2 {
		t.Errorf("narrow strip = %d rows, want 2:\n%s", len(wrapped), plainLines(wrapped))
	}
	assertContains(t, plainLines(wrapped), "Codex week 95%", "Claude Code 5h reset", "Kimi Code week 3%")

	// More providers than two rows hold: the rest are counted, and a provider
	// is shown whole or not at all.
	crowded := quotaState{loaded: true}
	for i := 0; i < 9; i++ {
		crowded.resp.Providers = append(crowded.resp.Providers, quota.ProviderQuota{
			Provider: fmt.Sprintf("p%d", i), Label: fmt.Sprintf("Provider %d", i), Status: quota.StatusStale,
			Windows: []quota.Window{{ID: "5h", UsedPercent: float64(i * 10), WindowMinutes: 300}},
		})
	}
	for _, width := range []int{30, 40, minWidth - 6, 74, 94, 134} {
		rows := renderQuotaStrip(s, width, crowded, true)
		assertRowsFit(t, fmt.Sprintf("crowded strip at %d", width), rows, width, 2)
		crowdedText := plainLines(rows)
		shown := strings.Count(crowdedText, "% stale")
		if width >= minWidth-6 {
			assertContains(t, crowdedText, fmt.Sprintf("+%d more", 9-shown))
			if strings.Count(crowdedText, "Provider ") != shown {
				t.Errorf("a provider is cut short at width %d:\n%s", width, crowdedText)
			}
		}
	}

	// The strip's colour follows the same thresholds as the tab.
	if !strings.Contains(joined(strip), s.Danger.Bold(true).Render("95%")) {
		t.Error("95% should be drawn in the danger tone")
	}
	upcoming := quotaState{resp: sampleQuotas(), loaded: true}
	upcoming.resp.Providers[1].Windows[0].ResetsAt = testNow.Add(time.Hour).Unix()
	if !strings.Contains(joined(renderQuotaStrip(s, 134, upcoming, true)), s.Warn.Bold(true).Render("71%")) {
		t.Error("71% should be drawn in the warning tone")
	}
	if !strings.Contains(joined(strip), s.Success.Bold(true).Render("3%")) {
		t.Error("3% should be drawn in the ok tone")
	}
}

func TestOverviewQuotaStripStates(t *testing.T) {
	s := newStyles()
	if got := renderQuotaStrip(s, 100, quotaState{}, false); got != nil {
		t.Errorf("no quota service: strip = %q, want none", plainLines(got))
	}
	assertContains(t, plainLines(renderQuotaStrip(s, 100, quotaState{loading: true}, true)), "Quotas  loading…")
	nothing := quotaState{loaded: true, resp: quota.Response{Providers: []quota.ProviderQuota{{Provider: quota.ProviderKimi, Status: quota.StatusUnavailable, Help: "log in"}}}}
	assertContains(t, plainLines(renderQuotaStrip(s, 100, nothing, true)), "Quotas  no live limits — see tab 7 for setup")
}

func TestOverviewIncludesTheQuotaStripOnlyWithAQuotaService(t *testing.T) {
	m := newTestModel(100, 30)
	assertContains(t, plain(m.render()), "Quotas  Codex week 95%")

	m.opts.Quotas = nil
	m.quotas = quotaState{}
	overview := plain(m.render())
	assertNotContains(t, overview, "Codex week", "Quotas  ")
	m.activeTab = tabQuotas
	assertContains(t, plain(m.render()), "Quotas are unavailable: this session has no quota service.")
}

func TestQuotasLoadAsTheirOwnCommand(t *testing.T) {
	quotas := &fakeQuotas{resp: sampleQuotas()}
	m, _ := newRegistryModel(t, quotas)
	if m.quotas.loaded {
		t.Fatal("quotas marked loaded before Init")
	}
	drain(t, m, m.Init())
	if got := quotas.calls.Load(); got != 1 {
		t.Fatalf("Init asked for quotas %d times, want 1", got)
	}
	if !m.quotas.loaded || m.quotas.loading || len(m.quotas.resp.Providers) != 4 {
		t.Fatalf("quota state after load = %+v", m.quotas)
	}

	// They do not depend on the selected source: with no usable source the
	// Quotas tab still works.
	orphan := newModel(source.NewRegistry(source.SourceOpenCode), source.SourceOpenCode, Options{Quotas: quotas})
	orphan.now = func() time.Time { return testNow }
	drain(t, orphan, orphan.Init())
	if orphan.loaded || orphan.loadErr == nil {
		t.Fatalf("a registry with no sources should fail the usage snapshot (loaded=%v err=%v)", orphan.loaded, orphan.loadErr)
	}
	if !orphan.quotas.loaded {
		t.Fatal("quotas did not load without a usable source")
	}
	orphan.activeTab = tabQuotas
	assertContains(t, plain(orphan.render()), "Codex · Pro", "● Live")
	orphan.activeTab = tabDaily
	assertContains(t, plain(orphan.render()), "Could not load", "Press r to retry, or S to pick another source.")
}

func TestNilQuotaProviderNeverLoadsQuotas(t *testing.T) {
	m, _ := newRegistryModel(t, nil)
	if m.hasQuotas() || m.loadQuotas() != nil {
		t.Fatal("a session without a quota service must not schedule a quota load")
	}
	drain(t, m, m.Init())
	press(t, m, "r", "7", "j", "G")
	if m.quotas.loaded || m.quotas.loading {
		t.Errorf("quota state changed without a provider: %+v", m.quotas)
	}
	assertContains(t, plain(m.render()), "Quotas are unavailable: this session has no quota service.")
	if m.busy() {
		t.Error("model is stuck busy without a quota provider")
	}
}
