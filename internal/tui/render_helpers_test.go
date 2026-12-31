package tui

import (
	"strings"
	"testing"
	"time"

	lipgloss "charm.land/lipgloss/v2"

	"opencode-dashboard/internal/stats"
)

func TestFormatInt(t *testing.T) {
	tests := []struct {
		name     string
		input    int64
		expected string
	}{
		{name: "zero", input: 0, expected: "0"},
		{name: "single digit", input: 5, expected: "5"},
		{name: "two digits", input: 42, expected: "42"},
		{name: "three digits", input: 999, expected: "999"},
		{name: "one thousand", input: 1000, expected: "1,000"},
		{name: "ten thousand", input: 10000, expected: "10,000"},
		{name: "one million", input: 1000000, expected: "1,000,000"},
		{name: "one billion", input: 1000000000, expected: "1,000,000,000"},
		{name: "mixed digits", input: 1234567, expected: "1,234,567"},
		{name: "negative", input: -1234, expected: "-1,234"},
		{name: "negative large", input: -1234567890, expected: "-1,234,567,890"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := formatInt(tt.input)
			if result != tt.expected {
				t.Errorf("formatInt(%d) = %q, want %q", tt.input, result, tt.expected)
			}
		})
	}
}

func TestFormatCompactInt(t *testing.T) {
	tests := []struct {
		name     string
		input    int64
		expected string
	}{
		{name: "zero", input: 0, expected: "0"},
		{name: "hundreds", input: 999, expected: "999"},
		{name: "one thousand exact", input: 1000, expected: "1k"},
		{name: "one thousand decimal", input: 1500, expected: "1.5k"},
		{name: "ten thousand", input: 10000, expected: "10k"},
		{name: "hundred thousand", input: 100000, expected: "100k"},
		{name: "one million exact", input: 1000000, expected: "1m"},
		{name: "one million decimal", input: 2500000, expected: "2.5m"},
		{name: "ten million", input: 10000000, expected: "10m"},
		{name: "one billion exact", input: 1000000000, expected: "1b"},
		{name: "one billion decimal", input: 3500000000, expected: "3.5b"},
		{name: "negative thousand", input: -2500, expected: "-2.5k"},
		{name: "negative million", input: -5000000, expected: "-5m"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := formatCompactInt(tt.input)
			if result != tt.expected {
				t.Errorf("formatCompactInt(%d) = %q, want %q", tt.input, result, tt.expected)
			}
		})
	}
}

func TestFormatMoney(t *testing.T) {
	tests := []struct {
		name     string
		input    float64
		expected string
	}{
		{name: "zero", input: 0, expected: "$0.00"},
		{name: "small decimal", input: 0.01, expected: "$0.01"},
		{name: "one dollar", input: 1, expected: "$1.00"},
		{name: "cents", input: 1.5, expected: "$1.50"},
		{name: "tens", input: 10.99, expected: "$10.99"},
		{name: "hundreds", input: 123.45, expected: "$123.45"},
		{name: "thousands", input: 1234.56, expected: "$1234.56"},
		{name: "large", input: 12345.67, expected: "$12345.67"},
		{name: "negative", input: -10.5, expected: "$-10.50"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := formatMoney(tt.input)
			if result != tt.expected {
				t.Errorf("formatMoney(%f) = %q, want %q", tt.input, result, tt.expected)
			}
		})
	}
}

func TestTotalTokenStatsIncludesEveryDisjointBucket(t *testing.T) {
	tokens := stats.TokenStats{
		Input:     100,
		Output:    20,
		Reasoning: 5,
		Cache:     stats.CacheStats{Read: 40, Write: 10},
	}
	if got, want := totalTokenStats(tokens), int64(175); got != want {
		t.Fatalf("totalTokenStats() = %d, want %d", got, want)
	}
	if got, want := totalDayTokens(tokens), int64(175); got != want {
		t.Fatalf("totalDayTokens() = %d, want %d", got, want)
	}
}

func TestAsciiBar(t *testing.T) {
	tests := []struct {
		name     string
		value    float64
		maxValue float64
		width    int
		expected string
	}{
		{name: "zero value", value: 0, maxValue: 100, width: 10, expected: ""},
		{name: "zero max", value: 50, maxValue: 0, width: 10, expected: ""},
		{name: "negative value", value: -5, maxValue: 100, width: 10, expected: ""},
		{name: "negative max", value: 50, maxValue: -10, width: 10, expected: ""},
		{name: "zero width", value: 50, maxValue: 100, width: 0, expected: ""},
		{name: "full bar", value: 100, maxValue: 100, width: 5, expected: "█████"},
		{name: "half bar", value: 50, maxValue: 100, width: 10, expected: "█████"},
		{name: "quarter bar", value: 25, maxValue: 100, width: 8, expected: "██"},
		{name: "exceeds max", value: 150, maxValue: 100, width: 5, expected: "█████"},
		{name: "small fraction", value: 1, maxValue: 100, width: 10, expected: "█"},
		{name: "single char width", value: 50, maxValue: 100, width: 1, expected: "█"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := asciiBar(tt.value, tt.maxValue, tt.width)
			if result != tt.expected {
				t.Errorf("asciiBar(%f, %f, %d) = %q, want %q", tt.value, tt.maxValue, tt.width, result, tt.expected)
			}
		})
	}
}

func TestTruncateWithEllipsis(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		width    int
		expected string
	}{
		{name: "empty string", input: "", width: 10, expected: ""},
		{name: "fits exactly", input: "hello", width: 5, expected: "hello"},
		{name: "fits with room", input: "hello", width: 10, expected: "hello"},
		{name: "truncated", input: "hello world", width: 8, expected: "hello w…"},
		{name: "width equals length minus one", input: "hello", width: 4, expected: "hel…"},
		{name: "width one", input: "hello", width: 1, expected: "…"},
		{name: "width zero", input: "hello", width: 0, expected: ""},
		{name: "negative width", input: "hello", width: -5, expected: ""},
		{name: "unicode chars", input: "héllo wörld", width: 8, expected: "héllo w…"},
		{name: "emoji fits", input: "hello 🌍", width: 8, expected: "hello 🌍"},
		// Width is measured in terminal cells: the emoji is two cells wide, so
		// it no longer fits beside the ellipsis.
		{name: "emoji truncated", input: "hello 🌍 world", width: 8, expected: "hello …"},
		{name: "wide runes", input: "日本語のプロジェクト", width: 7, expected: "日本語…"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := truncateWithEllipsis(tt.input, tt.width)
			if result != tt.expected {
				t.Errorf("truncateWithEllipsis(%q, %d) = %q, want %q", tt.input, tt.width, result, tt.expected)
			}
		})
	}
}

func TestClamp(t *testing.T) {
	tests := []struct {
		name     string
		value    int
		minV     int
		maxV     int
		expected int
	}{
		{name: "within range", value: 5, minV: 0, maxV: 10, expected: 5},
		{name: "below min", value: -5, minV: 0, maxV: 10, expected: 0},
		{name: "above max", value: 15, minV: 0, maxV: 10, expected: 10},
		{name: "at min", value: 0, minV: 0, maxV: 10, expected: 0},
		{name: "at max", value: 10, minV: 0, maxV: 10, expected: 10},
		{name: "negative range", value: -15, minV: -20, maxV: -10, expected: -15},
		{name: "below negative min", value: -25, minV: -20, maxV: -10, expected: -20},
		{name: "above negative max", value: -5, minV: -20, maxV: -10, expected: -10},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := clamp(tt.value, tt.minV, tt.maxV)
			if result != tt.expected {
				t.Errorf("clamp(%d, %d, %d) = %d, want %d", tt.value, tt.minV, tt.maxV, result, tt.expected)
			}
		})
	}
}

func TestProgressBar(t *testing.T) {
	s := newStyles()
	tests := []struct {
		name             string
		value            float64
		maxValue         float64
		width            int
		shouldContain    string
		shouldNotContain string
	}{
		{name: "zero value", value: 0, maxValue: 100, width: 10, shouldContain: "░░░░░░░░░░"},
		{name: "zero max", value: 50, maxValue: 0, width: 10, shouldContain: "░░░░░░░░░░"},
		{name: "negative value", value: -5, maxValue: 100, width: 10, shouldContain: "░░░░░░░░░░"},
		{name: "negative max", value: 50, maxValue: -10, width: 10, shouldContain: "░░░░░░░░░░"},
		{name: "zero width", value: 50, maxValue: 100, width: 0, shouldContain: ""},
		{name: "full bar", value: 100, maxValue: 100, width: 5, shouldContain: "█████"},
		{name: "half bar", value: 50, maxValue: 100, width: 10, shouldContain: "█", shouldNotContain: "░░░░░░"},
		{name: "exceeds max", value: 150, maxValue: 100, width: 5, shouldContain: "█████"},
		{name: "small value", value: 1, maxValue: 100, width: 10, shouldContain: "░"},
		{name: "single char width", value: 50, maxValue: 100, width: 1, shouldContain: "█"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := progressBar(s, tt.value, tt.maxValue, tt.width)
			if tt.shouldContain != "" && !strings.Contains(result, tt.shouldContain) {
				t.Errorf("progressBar() = %q, should contain %q", result, tt.shouldContain)
			}
			if tt.shouldNotContain != "" && strings.Contains(result, tt.shouldNotContain) {
				t.Errorf("progressBar() = %q, should NOT contain %q", result, tt.shouldNotContain)
			}
			// Verify ANSI color codes are present (styled output)
			if tt.width > 0 && tt.value > 0 && tt.maxValue > 0 {
				if !strings.Contains(result, "\x1b[") {
					t.Errorf("progressBar() should contain ANSI codes for styled output, got %q", result)
				}
			}
		})
	}
}

func TestProgressBarWithPercent(t *testing.T) {
	s := newStyles()
	tests := []struct {
		name          string
		value         float64
		maxValue      float64
		width         int
		shouldContain string
	}{
		{name: "zero value", value: 0, maxValue: 100, width: 12, shouldContain: "  0%"},
		{name: "full bar with percent", value: 100, maxValue: 100, width: 12, shouldContain: "100%"},
		{name: "half bar with percent", value: 50, maxValue: 100, width: 12, shouldContain: " 50%"},
		{name: "narrow width", value: 50, maxValue: 100, width: 7, shouldContain: " 50%"},
		{name: "very narrow width", value: 50, maxValue: 100, width: 5, shouldContain: " 50%"},
		{name: "exceeds max", value: 150, maxValue: 100, width: 12, shouldContain: "100%"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := progressBarWithPercent(s, tt.value, tt.maxValue, tt.width)
			if !strings.Contains(result, tt.shouldContain) {
				t.Errorf("progressBarWithPercent() = %q, should contain %q", result, tt.shouldContain)
			}
			// Verify ANSI color codes are present for valid values
			if tt.width >= 8 && tt.value > 0 && tt.maxValue > 0 {
				if !strings.Contains(result, "\x1b[") {
					t.Errorf("progressBarWithPercent() should contain ANSI codes for styled output, got %q", result)
				}
			}
		})
	}
}

func TestToolHealthMatchesTheWeb(t *testing.T) {
	s := newStyles()
	tests := []struct {
		name                string
		successes, failures int64
		health              toolHealth
		rate, badge         string
	}{
		{"nothing finished", 0, 0, toolNoResults, "--", "--"},
		{"clean", 40, 0, toolClean, "100%", "OK"},
		{"a few errors", 99, 1, toolSomeErrors, "99%", "WARN"},
		{"just under the high bar", 91, 9, toolSomeErrors, "91%", "WARN"},
		{"at the high bar", 90, 10, toolHighErrors, "90%", "HIGH"},
		{"too few runs to call it high", 2, 2, toolSomeErrors, "50%", "WARN"},
		{"enough runs", 3, 2, toolHighErrors, "60%", "HIGH"},
		{"everything failed", 0, 7, toolHighErrors, "0%", "HIGH"},
		{"fractional", 2, 1, toolSomeErrors, "66.7%", "WARN"},
		{"never rounded up to 100%", 99_999, 1, toolSomeErrors, "99.9%", "WARN"},
		{"never rounded down to 0%", 1, 99_999, toolHighErrors, "<0.1%", "HIGH"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := toolHealthOf(tt.successes, tt.failures); got != tt.health {
				t.Errorf("health = %v, want %v", got, tt.health)
			}
			if got := formatToolRate(tt.successes, tt.failures); got != tt.rate {
				t.Errorf("rate = %q, want %q", got, tt.rate)
			}
			if got := plain(renderToolRate(s, tt.successes, tt.failures)); got != tt.rate {
				t.Errorf("rendered rate = %q, want %q", got, tt.rate)
			}
			if got := plain(renderToolStatus(s, tt.successes, tt.failures)); got != tt.badge {
				t.Errorf("badge = %q, want %q", got, tt.badge)
			}
		})
	}

	// The rate carries the health colour, so it still signals trouble on
	// terminals too narrow for the STATUS column.
	clean, some, high := renderToolRate(s, 10, 0), renderToolRate(s, 99, 1), renderToolRate(s, 1, 9)
	if clean != "100%" {
		t.Errorf("a clean rate should be unstyled, got %q", clean)
	}
	if some != s.Warn.Render("99%") || high != s.Danger.Render("10%") {
		t.Errorf("rates are not toned by health: %q %q", some, high)
	}
}

func TestCompactMetricCard(t *testing.T) {
	s := newStyles()
	tests := []struct {
		name          string
		title         string
		value         string
		detail        string
		width         int
		shouldContain string
		shouldBeEmpty bool
	}{
		{name: "width below 20 returns empty", title: "Test", value: "42", detail: "today", width: 15, shouldBeEmpty: true},
		{name: "basic card with title and value", title: "Sessions", value: "42", detail: "", width: 24, shouldContain: "Sessions"},
		{name: "card with detail", title: "Cost", value: "$1.23", detail: "today", width: 30, shouldContain: "today"},
		{name: "card at minimum width 20", title: "X", value: "1", detail: "", width: 20, shouldContain: "X"},
		{name: "truncated detail", title: "LongTitle", value: "999", detail: "very long detail text that exceeds width", width: 36, shouldContain: "LongTitle"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := compactMetricCard(s, tt.title, tt.value, tt.detail, tt.width)
			if tt.shouldBeEmpty {
				if result != "" {
					t.Errorf("compactMetricCard() expected empty, got %q", result)
				}
				return
			}
			if result == "" {
				t.Errorf("compactMetricCard() expected non-empty for width=%d", tt.width)
			}
			if tt.shouldContain != "" && !strings.Contains(result, tt.shouldContain) {
				t.Errorf("compactMetricCard() = %q, should contain %q", result, tt.shouldContain)
			}
			if !strings.Contains(result, "\x1b[") {
				t.Errorf("compactMetricCard() should contain ANSI codes, got %q", result)
			}
		})
	}
}

func TestMetricCardsKeepOneHeightHoweverLongTheirText(t *testing.T) {
	s := newStyles()
	long := "1,234,567 in • 987,654 out • 111,111 reason • and then some more"
	for _, width := range []int{18, 22, 28, 40} {
		short := metricCard(s, "Sessions", "12", "today", width)
		wordy := metricCard(s, "A very long card title indeed", "2,531,721,276,000", long, width)
		if lipgloss.Height(short) != 5 || lipgloss.Height(wordy) != 5 {
			t.Errorf("width %d: card heights %d and %d, want 5 and 5", width, lipgloss.Height(short), lipgloss.Height(wordy))
		}
		if lipgloss.Width(wordy) != width {
			t.Errorf("width %d: card rendered %d columns wide", width, lipgloss.Width(wordy))
		}
	}
	for _, width := range []int{20, 24, 31, 60} {
		card := compactMetricCard(s, "Avg $/msg with a long label", "$1,234,567.89", long, width)
		if lipgloss.Height(card) != 3 {
			t.Errorf("width %d: compact card is %d rows, want 3", width, lipgloss.Height(card))
		}
		if lipgloss.Width(card) != width {
			t.Errorf("width %d: compact card rendered %d columns wide", width, lipgloss.Width(card))
		}
	}
}

func TestFormatTokensCompact(t *testing.T) {
	tokens := stats.TokenStats{Input: 1_234_567, Output: 900_000, Reasoning: 100_000, Cache: stats.CacheStats{Read: 40_000, Write: 2_000}}
	if got, want := formatTokensCompact(tokens), "1.2m in • 1m out • 42k cache"; got != want {
		t.Errorf("formatTokensCompact() = %q, want %q", got, want)
	}
}

func TestRelativeTimeMatchesTheWebWording(t *testing.T) {
	now := time.Date(2026, 7, 20, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		ago  time.Duration
		want string
	}{
		{0, "just now"},
		{9 * time.Second, "just now"},
		{10 * time.Second, "10s ago"},
		{59 * time.Second, "59s ago"},
		{60 * time.Second, "1m ago"},
		{44 * time.Minute, "44m ago"},
		{3 * time.Hour, "3h ago"},
		{50 * time.Hour, "2d ago"},
		{-5 * time.Second, "just now"}, // clock skew never reads as the future
	}
	for _, tt := range tests {
		if got := relativeTime(now.Add(-tt.ago), now); got != tt.want {
			t.Errorf("relativeTime(%s ago) = %q, want %q", tt.ago, got, tt.want)
		}
	}
	if got := loadedLabel(time.Time{}, true, now); got != "never" {
		t.Errorf("loadedLabel(zero) = %q, want never", got)
	}
}

// Codex over 7 days on 2026-12-31: 64,952 requests priced at API rates and
// 8,883 for models without a published price. The aggregate's status is
// "mixed", which used to drop the estimate marker from the largest figures.
func TestMixedCostsDiscloseEstimatesAndGaps(t *testing.T) {
	codex := &stats.CostProvenance{Status: stats.CostMixed, ComputedCount: 64952, EstimatedCount: 64952, MissingCount: 8883}
	if got := plainCostProv(14187.58, stats.CostMixed, codex); got != "~$14187.58+" {
		t.Errorf("estimated total with a 12%% gap = %q, want ~$14187.58+", got)
	}
	// Claude Code over the same days: 50 of 72,858 requests without usage. The
	// gap is far below what would change the reading, and nothing is estimated.
	claude := &stats.CostProvenance{Status: stats.CostMixed, ComputedCount: 72808, MissingCount: 50}
	if got := plainCostProv(9031.77, stats.CostMixed, claude); got != "$9031.77" {
		t.Errorf("computed total with a 0.07%% gap = %q, want $9031.77", got)
	}
	claude.MissingCount = 7300
	if got := plainCostProv(9031.77, stats.CostMixed, claude); got != "$9031.77+" {
		t.Errorf("computed total with a 9%% gap = %q, want $9031.77+", got)
	}
}

func TestCostTallyMarksTotalsFromTheirRows(t *testing.T) {
	var none costTally
	if got := none.mark(); got != (costMark{}) {
		t.Errorf("empty tally = %+v, want no marks", got)
	}

	// The Codex Models tab: priced models plus one with no published price.
	var codex costTally
	codex.add(stats.CostMixed, &stats.CostProvenance{ComputedCount: 64933, EstimatedCount: 64933, MissingCount: 120})
	codex.add(stats.CostMissing, &stats.CostProvenance{MissingCount: 8763})
	if got := codex.mark().text(14187.58, false); got != "~$14187.58+" {
		t.Errorf("Codex models total = %q, want ~$14187.58+", got)
	}

	var unpriced costTally
	unpriced.add(stats.CostMissing, &stats.CostProvenance{MissingCount: 3})
	if got := unpriced.mark().text(0, false); got != "Unknown" {
		t.Errorf("total of unpriced rows = %q, want Unknown", got)
	}
}

func TestProvenanceLegendIsOneLineAndOnlyForMarkedCosts(t *testing.T) {
	s := newStyles()
	if got := renderProvenanceLegend(s, 100, costMark{}); got != "" {
		t.Errorf("plain costs need no legend, got %q", plain(got))
	}
	legend := renderProvenanceLegend(s, 100, costMark{estimate: true, partial: true, missing: true})
	if lipgloss.Height(legend) != 1 {
		t.Errorf("legend is %d rows", lipgloss.Height(legend))
	}
	assertContains(t, plain(legend), "~ estimate, not billed spend", "+ some requests have no price", "? unknown")
	if narrow := renderProvenanceLegend(s, 24, costMark{estimate: true, partial: true, missing: true}); lipgloss.Width(narrow) > 24 {
		t.Errorf("legend is %d columns wide in a 24-column view", lipgloss.Width(narrow))
	}
}

func TestEstimatedCostsCarryTheTildeMarker(t *testing.T) {
	s := newStyles()
	tests := []struct {
		status stats.CostStatus
		dense  bool
		want   string
	}{
		{stats.CostEstimatedAPIEquivalent, true, "~$12.50"},
		{stats.CostApproximate, false, "~$12.50"},
		{stats.CostReported, true, "$12.50"},
		{stats.CostComputed, true, "$12.50"},
		{stats.CostMixed, true, "$12.50"},
		{stats.CostMissing, true, "?"},
		{stats.CostMissing, false, "Unknown"},
	}
	for _, tt := range tests {
		if got := plain(formatMoneyProv(s, 12.5, tt.status, nil, tt.dense)); got != tt.want {
			t.Errorf("formatMoneyProv(%q, dense=%v) = %q, want %q", tt.status, tt.dense, got, tt.want)
		}
	}
	// The provenance record is consulted when the flat status is absent.
	prov := &stats.CostProvenance{Status: stats.CostEstimatedAPIEquivalent}
	if got := plainCostProv(3, "", prov); got != "~$3.00" {
		t.Errorf("plainCostProv with provenance = %q, want ~$3.00", got)
	}
}
