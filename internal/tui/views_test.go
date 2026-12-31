package tui

import (
	"fmt"
	"strings"
	"testing"

	lipgloss "charm.land/lipgloss/v2"

	"opencode-dashboard/internal/source"
	"opencode-dashboard/internal/stats"
)

// assertRowsFit fails if a view produced more rows than it was given or a row
// wider than its width.
func assertRowsFit(t *testing.T, label string, lines []string, width, height int) {
	t.Helper()
	if len(lines) > height {
		t.Errorf("%s: %d rows in a %d-row view:\n%s", label, len(lines), height, plainLines(lines))
	}
	for i, line := range lines {
		if strings.Contains(line, "\n") {
			t.Errorf("%s: row %d holds a line break: %q", label, i, plain(line))
		}
		if got := lipgloss.Width(line); got > width {
			t.Errorf("%s: row %d is %d columns in a %d-column view: %q", label, i, got, width, plain(line))
		}
	}
}

// --- Overview ---------------------------------------------------------------

func TestOverviewRendersRequestsSeparatelyAndCountsRequestOnlyActivity(t *testing.T) {
	data := dashboardData{AllOverview: source.AllSourcesOverview{
		Total: stats.OverviewStats{Sessions: 2, Messages: 11, Requests: 7, Days: 1},
		Sources: []source.SourceOverview{
			{SourceID: "kimi_code", Label: "Kimi Code", Overview: stats.OverviewStats{Messages: 11, Requests: 7}},
			{SourceID: "codex", Label: "Codex"},
		},
	}}

	result := plainLines(renderOverview(newStyles(), 140, 34, data, quotaState{}, false))
	assertContains(t, result, "Messages", "Requests", "MSGS", "REQS", "1 / 2", "outbound attempts")
}

func TestOverviewShowsNoAuditBannersAndNoCombinedCost(t *testing.T) {
	data := dashboardData{AllOverview: source.AllSourcesOverview{
		Total: stats.OverviewStats{Sessions: 2, Messages: 11, Requests: 7, Cost: 4321.09},
		Sources: []source.SourceOverview{{
			SourceID: string(source.SourceKimiCode),
			Label:    "Kimi Code",
			Overview: stats.OverviewStats{
				Cost: 12.5, CostStatus: stats.CostEstimatedAPIEquivalent,
				RequestAccounting: &stats.RequestAccounting{UsageUnavailable: 2, TraceCoverage: stats.TraceCoverageMixed},
			},
		}},
	}}
	for _, size := range [][2]int{{74, 19}, {134, 34}} {
		result := plainLines(renderOverview(newStyles(), size[0], size[1], data, quotaState{}, false))
		// Request-accounting disclosures are an audit concern; the web shows them.
		assertNotContains(t, result, "Kimi accounting", "usage-unavailable", "trace coverage", "canonical usage")
		// Sources mix real spend with estimates, so there is no combined total.
		assertNotContains(t, result, "4,321", "4321")
		// Cost honesty stays: the estimate marker and a one-line legend.
		assertContains(t, result, "~$12.50", "cost: ~ estimate, not billed spend")
	}
}

func TestOverviewPerSourceRowsAndErrors(t *testing.T) {
	result := plainLines(renderOverview(newStyles(), 134, 34, sampleData(), quotaState{}, false))
	for _, id := range source.KnownIDs() {
		assertContains(t, result, "Source "+string(id))
	}
	assertContains(t, result, "Usage by source", "SOURCE", "SESS", "TOKENS", "COST", "SHARE",
		"⚠ sources unavailable: qwen_code",
		"Token distribution", "Cache read", "Efficiency (combined)", "Msgs / session", "460.2",
		"Top signals across sources", "Models", "Projects", "Tools", "14k runs")
}

func TestOverviewZeroData(t *testing.T) {
	lines := renderOverview(newStyles(), 100, 22, dashboardData{}, quotaState{}, false)
	assertRowsFit(t, "empty overview", lines, 100, 22)
	assertContains(t, plainLines(lines), "Sessions 0", "Usage by source", "No sources available", "No model/project/tool data")
}

func TestOverviewKeepsThePerSourceTableOnShortTerminals(t *testing.T) {
	s := newStyles()
	data := sampleData()
	quotas := quotaState{resp: sampleQuotas(), loaded: true}

	// An 80x24 terminal leaves 74x19: headline strip, every source row and
	// the quota strip stay; the detail panels give way.
	short := renderOverview(s, 74, 19, data, quotas, true)
	assertRowsFit(t, "80x24 overview", short, 74, 19)
	text := plainLines(short)
	for _, id := range source.KnownIDs() {
		assertContains(t, text, "Source "+string(id))
	}
	assertContains(t, text, "Sessions 1.2k", "Quotas", "Activity", "requests/day")
	assertNotContains(t, text, "Top signals", "┌")

	// A tall terminal shows everything, with full cards of equal height.
	tall := renderOverview(s, 134, 34, data, quotas, true)
	assertRowsFit(t, "140x42 overview", tall, 134, 34)
	assertContains(t, plainLines(tall), "┌", "30 days", "Sources active", "Top signals across sources", "Efficiency (combined)", "Quotas", "Activity")
	if tall[0] == "" || !strings.HasPrefix(plain(tall[0]), "┌") || !strings.HasPrefix(plain(tall[4]), "└") {
		t.Errorf("headline cards are not exactly five rows:\n%s", plainLines(tall[:6]))
	}

	// However little room there is, the view never grows past it.
	for height := 1; height <= 40; height++ {
		for _, width := range []int{54, 74, 94, 134, 194} {
			assertRowsFit(t, fmt.Sprintf("overview %dx%d", width, height), renderOverview(s, width, height, data, quotas, true), width, height)
		}
	}
}

func TestTopSignalsNeverLeaveAHeadingWithNothingUnderIt(t *testing.T) {
	s := newStyles()
	ao := sampleAggregate()
	isHeading := func(line string) bool {
		line = strings.TrimSpace(line)
		return strings.HasPrefix(line, "Models ·") || strings.HasPrefix(line, "Projects ·") || strings.HasPrefix(line, "Tools ·")
	}

	for _, width := range []int{34, 45, 60, 97} {
		for rows := 1; rows <= 16; rows++ {
			lines := renderTopSignals(s, width, rows, ao)
			assertRowsFit(t, fmt.Sprintf("top signals %dx%d", width, rows), lines, width, max(rows, 1))
			text := strings.Split(plainLines(lines), "\n")
			for i, line := range text {
				if isHeading(line) && (i == len(text)-1 || isHeading(text[i+1])) {
					t.Errorf("%dx%d: heading %q has no leaders under it:\n%s", width, rows, line, strings.Join(text, "\n"))
				}
			}
		}
	}

	// Leaders are counted by their source prefix: models come from
	// claude_code, projects from codex, tools from antigravity.
	count := func(rows int) (models, projects, tools int) {
		text := plainLines(renderTopSignals(s, 60, rows, ao))
		return strings.Count(text, "\nclaude_code "), strings.Count(text, "\ncodex "), strings.Count(text, "\nantigravity ")
	}
	check := func(rows, wantModels, wantProjects, wantTools int) {
		t.Helper()
		if m, p, tl := count(rows); m != wantModels || p != wantProjects || tl != wantTools {
			t.Errorf("%d rows: %d models, %d projects, %d tools; want %d/%d/%d:\n%s", rows, m, p, tl,
				wantModels, wantProjects, wantTools, plainLines(renderTopSignals(s, 60, rows, ao)))
		}
	}
	check(4, 2, 0, 0)  // the title, one group, two leaders
	check(8, 3, 2, 0)  // two groups, the first taking the odd row
	check(10, 2, 2, 2) // all three groups, two leaders each
	check(13, 3, 3, 3) // room to spare: three of each
	check(40, 3, 3, 3) // never more
	if got := len(renderTopSignals(s, 60, 40, ao)); got != 13 {
		t.Errorf("full panel is %d rows, want 13", got)
	}

	// A group with a single leader does not strand the rows it cannot use.
	ao.TopModels = ao.TopModels[:1]
	check(8, 1, 3, 0)

	empty := plainLines(renderTopSignals(s, 60, 8, source.AllSourcesOverview{}))
	assertContains(t, empty, "Top signals across sources", "No model/project/tool data")
}

func TestTopSignalsShowWhatTheyAreRankedBy(t *testing.T) {
	s := newStyles()
	// The shared aggregate ranks models and projects by tokens, so a cheaper
	// model can lead a dearer one. Showing only cost would look mis-sorted.
	ao := source.AllSourcesOverview{
		TopModels: []stats.ModelEntry{
			{SourceID: "antigravity", ModelID: "big-and-cheap", Tokens: stats.TokenStats{Input: 400_000_000}, Cost: 168.43, CostStatus: stats.CostEstimatedAPIEquivalent},
			{SourceID: "claude_code", ModelID: "small-and-dear", Tokens: stats.TokenStats{Input: 90_000_000}, Cost: 296.13},
		},
		TopProjects: []stats.ProjectEntry{{SourceID: "codex", ProjectName: "proj", Tokens: stats.TokenStats{Output: 1_500_000}, Cost: 12.25}},
		TopTools:    []stats.ToolEntry{{SourceID: "codex", Name: "shell", Invocations: 14_300}},
	}

	narrow := plainLines(renderTopSignals(s, 45, 20, ao))
	assertContains(t, narrow, "Models · by tokens", "Projects · by tokens", "Tools · by runs",
		"big-and-cheap", "400m tok", "small-and-dear", "90m tok", "1.5m tok", "14.3k runs")
	// No room for a second value column: tokens only, never a lone cost.
	assertNotContains(t, narrow, "$")
	if strings.Index(narrow, "400m tok") > strings.Index(narrow, "90m tok") {
		t.Errorf("leaders are not in the aggregate's order:\n%s", narrow)
	}

	wide := plainLines(renderTopSignals(s, 65, 20, ao))
	assertContains(t, wide, "400m tok    ~$168.43", "90m tok     $296.13", "1.5m tok      $12.25", "14.3k runs")
	assertRowsFit(t, "wide signals", renderTopSignals(s, 65, 20, ao), 65, 20)
}

func TestTokenDistributionKeepsTheLargestKindsWhenShort(t *testing.T) {
	s := newStyles()
	// Largest first: cache read 9b, input 2.5b, cache write 400m, output 120m, reasoning 9m.
	td := sampleAggregate().TokenDistribution

	full := plainLines(renderTokenDistribution(s, 46, 6, td))
	assertContains(t, full, "Token distribution  total 12b", "Input", "Output", "Reasoning", "Cache read", "Cache write")

	three := renderTokenDistribution(s, 46, 4, td)
	assertRowsFit(t, "token distribution", three, 46, 4)
	text := plainLines(three)
	assertContains(t, text, "Input", "Cache read", "Cache write")
	assertNotContains(t, text, "Output", "Reasoning")
	// Kept kinds stay in their usual order.
	if strings.Index(text, "Input") > strings.Index(text, "Cache read") {
		t.Errorf("kinds reordered:\n%s", text)
	}

	one := plainLines(renderTokenDistribution(s, 46, 2, td))
	assertContains(t, one, "Token distribution", "Cache read")
	assertNotContains(t, one, "Input", "Cache write")
	if title := renderTokenDistribution(s, 46, 1, td); len(title) != 1 {
		t.Errorf("one row should hold just the title, got %d rows", len(title))
	}
}

func TestOverviewDetailFitsTheRowsItIsGiven(t *testing.T) {
	s := newStyles()
	ao := sampleAggregate()
	for _, width := range []int{54, 71, 72, 94, 134, 194} {
		full := renderOverviewDetail(s, width, 0, ao)
		assertRowsFit(t, fmt.Sprintf("detail %d", width), full, width, len(full))
		assertContains(t, plainLines(full), "Token distribution", "Top signals across sources", "Efficiency (combined)", "Tools")
		for rows := 1; rows <= len(full)+3; rows++ {
			lines := renderOverviewDetail(s, width, rows, ao)
			assertRowsFit(t, fmt.Sprintf("detail %dx%d", width, rows), lines, width, rows)
			text := strings.Split(plainLines(lines), "\n")
			last := strings.TrimSpace(text[len(text)-1])
			if i := strings.LastIndex(last, "│"); i >= 0 {
				last = strings.TrimSpace(last[i+len("│"):])
			}
			switch last {
			case "Models", "Projects", "Tools", "Efficiency (combined)", "Top signals across sources":
				t.Errorf("detail %dx%d ends on a bare heading:\n%s", width, rows, strings.Join(text, "\n"))
			}
		}
	}
}

func TestOverviewLegendCoversTheLeaders(t *testing.T) {
	s := newStyles()
	data := sampleData()
	for i := range data.AllOverview.Sources {
		data.AllOverview.Sources[i].Overview.CostStatus = stats.CostReported
	}
	for i := range data.AllOverview.TopModels {
		data.AllOverview.TopModels[i].CostStatus = stats.CostReported
	}
	plainCosts := plainLines(renderOverview(s, 134, 44, data, quotaState{}, false))
	assertNotContains(t, plainCosts, "cost: ", "~$")

	// One estimated leader is enough to need the legend.
	data.AllOverview.TopModels[1].CostStatus = stats.CostEstimatedAPIEquivalent
	marked := plainLines(renderOverview(s, 134, 44, data, quotaState{}, false))
	assertContains(t, marked, "~$99.50", "cost: ~ estimate, not billed spend")
	if strings.Count(marked, "~ estimate") != 1 {
		t.Errorf("legend should appear once:\n%s", marked)
	}

	// Where the leaders panel is too narrow to list costs, their markers are
	// not on screen and the legend does not mention them.
	unmarked := plainLines(renderOverview(s, 94, 44, data, quotaState{}, false))
	assertContains(t, unmarked, "Models · by tokens")
	assertNotContains(t, unmarked, "~$", "cost: ")
}

func TestCombineTrendRetainsRequests(t *testing.T) {
	sources := []source.SourceOverview{
		{Trend: []stats.DayStats{{Date: "2026-07-20", Messages: 4, Requests: 3}}},
		{Trend: []stats.DayStats{{Date: "2026-07-20", Messages: 5, Requests: 7}}},
	}
	got := combineTrend(sources)
	if len(got) != 1 {
		t.Fatalf("combined trend rows = %d, want 1", len(got))
	}
	if got[0].Messages != 9 || got[0].Requests != 10 {
		t.Fatalf("combined trend = messages %d, requests %d; want 9 and 10", got[0].Messages, got[0].Requests)
	}
}

func TestActivitySparklinePlotsRequestsRatherThanMessages(t *testing.T) {
	days := []stats.DayStats{
		{Date: "2026-07-18", Messages: 900, Requests: 0},
		{Date: "2026-07-19", Messages: 100, Requests: 17},
		{Date: "2026-07-20", Messages: 800, Requests: 3},
	}
	line := plain(renderActivitySparkline(newStyles(), 100, days))
	assertContains(t, line, "Activity", "requests/day", "peak 17 on 07-19", "latest 3", "▁█")
	assertNotContains(t, line, "messages", "900")

	for _, width := range []int{20, 30, 54, 74, 200} {
		if got := lipgloss.Width(renderActivitySparkline(newStyles(), width, days)); got > width {
			t.Errorf("sparkline is %d columns in a %d-column view", got, width)
		}
	}
	// More days than columns: the most recent ones are kept.
	many := make([]stats.DayStats, 400)
	for i := range many {
		many[i] = stats.DayStats{Date: fmt.Sprintf("2026-%03d", i), Requests: int64(i)}
	}
	if got := lipgloss.Width(renderActivitySparkline(newStyles(), 60, many)); got > 60 {
		t.Errorf("long sparkline is %d columns wide", got)
	}
}

// --- Daily ------------------------------------------------------------------

func TestDailyRowsNeverWrap(t *testing.T) {
	s := newStyles()
	daily := sampleData().Daily
	for _, metric := range []dailyMetric{dailyMetricCost, dailyMetricSessions, dailyMetricMessages, dailyMetricRequests, dailyMetricTokens} {
		for _, width := range []int{54, 69, 70, 74, 94, 134, 194} {
			for _, height := range []int{6, 10, 19, 22, 34, 42} {
				label := fmt.Sprintf("daily %s %dx%d", metric, width, height)
				lines := renderDaily(s, width, height, daily, "30d", metric, -1)
				assertRowsFit(t, label, lines, width, height)
				// The latest day is selected and visible, on one row with its value.
				if !strings.Contains(plainLines(lines), "> 06-30") {
					t.Errorf("%s: selected day is not visible:\n%s", label, plainLines(lines))
				}
			}
		}
	}
}

func TestDailySecondaryValueStaysOnTheRow(t *testing.T) {
	// Regression: "0 sess" used to wrap onto its own line.
	daily := stats.DailyStats{Days: []stats.DayStats{
		{Date: "2026-07-19", Sessions: 0, Messages: 3, Cost: 0},
		{Date: "2026-07-20", Sessions: 12345, Messages: 91, Cost: 1234.56},
	}}
	for _, width := range []int{70, 74, 94, 134} {
		text := plainLines(renderDaily(newStyles(), width, 20, daily, "7d", dailyMetricCost, -1))
		for _, line := range strings.Split(text, "\n") {
			if strings.Contains(line, "sess") && !strings.Contains(line, "07-") && !strings.Contains(line, "sessions") {
				t.Errorf("width %d: session count is on a row of its own: %q", width, line)
			}
		}
		assertContains(t, text, "07-19 · ···", "0 sess", "$1234.56", "12.3k sess")
	}
}

func TestDailyRowsCarryTheOtherMetricsWhenThereIsRoom(t *testing.T) {
	s := newStyles()
	daily := stats.DailyStats{Days: []stats.DayStats{
		{Date: "2026-07-19", Sessions: 2, Messages: 30, Requests: 28, Cost: 1.5, Tokens: stats.TokenStats{Input: 4000}},
		{Date: "2026-07-20", Sessions: 12, Messages: 4100, Requests: 3900, Cost: 12.25, CostStatus: stats.CostEstimatedAPIEquivalent, Tokens: stats.TokenStats{Input: 2_500_000}},
	}}
	row := func(width int, metric dailyMetric) string {
		lines := renderDaily(s, width, 20, daily, "7d", metric, -1)
		assertRowsFit(t, fmt.Sprintf("daily %s %d", metric, width), lines, width, 20)
		for _, line := range strings.Split(plainLines(lines), "\n") {
			if strings.HasPrefix(line, "> 07-20") {
				return line
			}
		}
		t.Fatalf("no selected row at width %d", width)
		return ""
	}

	// Too narrow for any: just the bar and its value.
	assertNotContains(t, row(54, dailyMetricCost), "sess", "msgs")
	// One extra column from 70 columns, more as the terminal widens, and the
	// bar never gives up its minimum for them.
	assertContains(t, row(74, dailyMetricCost), "~$12.25", "12 sess")
	assertNotContains(t, row(74, dailyMetricCost), "msgs")
	assertContains(t, row(94, dailyMetricCost), "12 sess", "4.1k msgs", "3.9k reqs")
	assertNotContains(t, row(94, dailyMetricCost), " tok")
	wide := row(134, dailyMetricCost)
	assertContains(t, wide, "~$12.25", "12 sess", "4.1k msgs", "3.9k reqs", "2.5m tok")
	if strings.Count(wide, "█") < dailyBarMinWidth {
		t.Errorf("the bar lost its minimum width to extra columns: %q", wide)
	}

	// The bars' own metric is never repeated as a column; cost joins instead.
	messages := row(134, dailyMetricMessages)
	assertContains(t, messages, "4.1k", "12 sess", "~$12.25", "3.9k reqs", "2.5m tok")
	assertNotContains(t, messages, "msgs")
	sessions := row(74, dailyMetricSessions)
	assertContains(t, sessions, "~$12.25")
	assertNotContains(t, sessions, "sess")

	// An estimated cost shown as a column still gets its legend; with no
	// cost on screen there is nothing to explain.
	legend := func(width int, metric dailyMetric) string {
		return plainLines(renderDaily(s, width, 20, daily, "7d", metric, -1))
	}
	assertContains(t, legend(134, dailyMetricMessages), "cost: ~ estimate, not billed spend")
	assertContains(t, legend(74, dailyMetricSessions), "cost: ~ estimate, not billed spend")
	assertNotContains(t, legend(74, dailyMetricMessages), "cost: ")
	assertNotContains(t, legend(54, dailyMetricSessions), "cost: ")
}

func TestDailySummaryLeavesTheTotalsToTheCards(t *testing.T) {
	s := newStyles()
	daily := sampleData().Daily

	// With cards: totals, average and peak value live in the cards; the line
	// keeps the latest change and the day of the peak.
	withCards := strings.Split(plainLines(renderDaily(s, 134, 34, daily, "30d", dailyMetricCost, -1)), "\n")
	assertContains(t, strings.Join(withCards, "\n"), "■ Total ~$5738.10", "■ Avg/day ~$191.27", "■ Peak ~$370.20")
	if got, want := strings.TrimSpace(withCards[1]), "Latest 06-30 ↑ ~$12.34 vs 06-29 • Peak on 06-30"; got != want {
		t.Errorf("summary beside cards = %q, want %q", got, want)
	}

	// Without cards the line carries the headline numbers itself.
	noCards := strings.Split(plainLines(renderDaily(s, 94, 19, daily, "30d", dailyMetricCost, -1)), "\n")
	if got, want := strings.TrimSpace(noCards[1]), "Total ~$5738.10 • Avg/day ~$191.27 • Latest 06-30 ↑ ~$12.34 vs 06-29 • Peak 06-30 ~$370.20"; got != want {
		t.Errorf("summary without cards = %q, want %q", got, want)
	}
	narrow := strings.Split(plainLines(renderDaily(s, 54, 19, daily, "30d", dailyMetricCost, -1)), "\n")
	if got, want := strings.TrimSpace(narrow[1]), "Total ~$5738.10 • Avg/day ~$191.27"; got != want {
		t.Errorf("narrow summary = %q, want %q", got, want)
	}
}

func TestCodexDailyCostSurfacesUseProvenance(t *testing.T) {
	missing := &stats.CostProvenance{Status: stats.CostMissing, Currency: "USD", MissingCount: 1}
	daily := stats.DailyStats{
		SourceID:       "codex",
		Granularity:    stats.GranularityDay,
		CostStatus:     stats.CostMissing,
		CostProvenance: missing,
		Days: []stats.DayStats{{
			SourceID: "codex", Date: "2026-07-17", Sessions: 1, Messages: 1,
			CostStatus: stats.CostMissing, CostProvenance: missing,
		}},
	}

	result := plainLines(renderDaily(newStyles(), 100, 30, daily, "7d", dailyMetricCost, 0))
	assertContains(t, result, "API cost estimate (USD)", "Total Unknown", "07-17 • Unknown", "cost: ? unknown")
	assertNotContains(t, result, "$0.00")
}

func TestDailyRequestsMetricUsesRequestCountWithoutChangingMessages(t *testing.T) {
	day := stats.DayStats{Messages: 91, Requests: 13}
	if got := dailyMetricValue(day, dailyMetricRequests); got != 13 {
		t.Fatalf("requests metric = %.0f, want 13", got)
	}
	if got := dailyMetricValue(day, dailyMetricMessages); got != 91 {
		t.Fatalf("messages metric = %.0f, want transcript count 91", got)
	}

	daily := stats.DailyStats{Days: []stats.DayStats{{Date: "2026-07-20", Sessions: 1, Messages: 91, Requests: 13}}}
	result := plainLines(renderDaily(newStyles(), 100, 24, daily, "7d", dailyMetricRequests, 0))
	assertContains(t, result, "Daily activity • 7d • requests", "07-20 • $0.00 • 1 sessions • 91 messages • 13 requests")
}

func TestDailyFooterDescribesTheSelectedDay(t *testing.T) {
	daily := sampleData().Daily
	latest := plainLines(renderDaily(newStyles(), 100, 30, daily, "30d", dailyMetricCost, -1))
	assertContains(t, latest, "06-30 • ~$370.20 • 2 sessions • 1,110 messages • 930 requests • 4.5m tokens")

	third := plainLines(renderDaily(newStyles(), 100, 30, daily, "30d", dailyMetricCost, 2))
	assertContains(t, third, "> 06-03", "06-03 • ~$37.02 • 3 sessions • 111 messages • 93 requests", "rows 1-")
	assertContains(t, third, "cost: ~ estimate, not billed spend")
	assertNotContains(t, third, "> 06-30")
}

func TestDailyHourlySeries(t *testing.T) {
	oneDay := stats.DailyStats{Granularity: stats.GranularityHour, Days: []stats.DayStats{
		{Date: "2026-07-20T13:00", Requests: 5},
		{Date: "2026-07-20T14:00", Requests: 9},
	}}
	text := plainLines(renderDaily(newStyles(), 100, 30, oneDay, "24h", dailyMetricRequests, -1))
	assertContains(t, text, "Hourly activity • 24h • requests", "  13h ·", "> 14h ↑", "■ Avg/hour", "■ Hours 2", "07-20 14h •")
	assertNotContains(t, text, "Avg/day")

	// Across several dates an hour alone is ambiguous, so the day is shown.
	multi := stats.DailyStats{Granularity: stats.GranularityHour, Days: []stats.DayStats{
		{Date: "2026-07-19T23:00", Requests: 5},
		{Date: "2026-07-20T00:00", Requests: 9},
	}}
	assertContains(t, plainLines(renderDaily(newStyles(), 100, 30, multi, "72h", dailyMetricRequests, -1)), "  19 23h ·", "> 20 00h ↑")
}

func TestDailyEmptyAndTallLayouts(t *testing.T) {
	s := newStyles()
	empty := renderDaily(s, 100, 30, stats.DailyStats{}, "7d", dailyMetricCost, -1)
	assertContains(t, plainLines(empty), "Daily activity • 7d • cost", "No activity in this range.")

	daily := sampleData().Daily
	tall := plainLines(renderDaily(s, 134, 34, daily, "30d", dailyMetricCost, -1))
	assertContains(t, tall, "■ Total ~$5738.10", "■ Avg/day ~$191.27", "■ Peak ~$370.20", "■ Days 30", "cost: ~ estimate, not billed spend")

	// Short terminals drop the cards; the bars keep their rows.
	short := plainLines(renderDaily(s, 74, 19, daily, "30d", dailyMetricCost, -1))
	assertNotContains(t, short, "■ Total")
	assertContains(t, short, "Total ~$5738.10", "> 06-30")
	if rows := strings.Count(short, "\n  06-") + strings.Count(short, "\n> 06-"); rows < 10 {
		t.Errorf("80x24 Daily shows only %d day rows:\n%s", rows, short)
	}
}

// --- Tables -----------------------------------------------------------------

// headerOf returns the table header row of a table tab.
func headerOf(t *testing.T, lines []string, firstColumn string) string {
	t.Helper()
	for _, line := range lines {
		if p := plain(line); strings.HasPrefix(strings.TrimSpace(p), firstColumn) {
			return p
		}
	}
	t.Fatalf("no %s header in:\n%s", firstColumn, plainLines(lines))
	return ""
}

func assertColumns(t *testing.T, header string, present, absent []string) {
	t.Helper()
	fields := map[string]bool{}
	for _, f := range strings.Fields(header) {
		fields[f] = true
	}
	for _, col := range present {
		if !fields[col] {
			t.Errorf("column %s missing from header %q", col, header)
		}
	}
	for _, col := range absent {
		if fields[col] {
			t.Errorf("column %s should be hidden in header %q", col, header)
		}
	}
}

func TestModelsColumnsByWidth(t *testing.T) {
	s := newStyles()
	items := sampleData().Models.Models
	render := func(width int) string {
		lines := renderModels(s, width, 30, items, len(items), tableViewState{sortLabel: "cost"})
		assertRowsFit(t, fmt.Sprintf("models %d", width), lines, width, 30)
		return headerOf(t, lines, "MODEL")
	}
	assertColumns(t, render(54), []string{"MODEL", "SESS", "MSG", "COST"}, []string{"PROVIDER", "AVG$", "SHARE", "TOKENS"})
	assertColumns(t, render(74), []string{"MODEL", "PROVIDER", "SESS", "MSG", "COST"}, []string{"AVG$", "SHARE", "TOKENS"})
	assertColumns(t, render(94), []string{"PROVIDER", "AVG$", "COST"}, []string{"SHARE", "TOKENS"})
	assertColumns(t, render(134), []string{"AVG$", "SHARE", "TOKENS"}, []string{"IN", "C_RD", "AT/MSG"})
	assertColumns(t, render(194), []string{"SHARE", "IN", "OUT", "REAS", "C_RD", "C_WR", "AT/MSG"}, []string{"TOKENS"})
}

func TestToolsColumnsByWidth(t *testing.T) {
	s := newStyles()
	items := sampleData().Tools.Tools
	render := func(width int) string {
		lines := renderTools(s, width, 30, items, len(items), tableViewState{sortLabel: "runs"})
		assertRowsFit(t, fmt.Sprintf("tools %d", width), lines, width, 30)
		return headerOf(t, lines, "TOOL")
	}
	// The success rate is the monitoring signal: it is never dropped.
	assertColumns(t, render(54), []string{"TOOL", "RUNS", "ERR", "RATE"}, []string{"OK", "SESS", "SHARE", "STATUS"})
	assertColumns(t, render(74), []string{"RUNS", "OK", "ERR", "RATE", "SESS"}, []string{"SHARE", "STATUS"})
	assertColumns(t, render(104), []string{"RATE", "SESS", "SHARE"}, []string{"STATUS"})
	assertColumns(t, render(134), []string{"RATE", "SHARE", "STATUS"}, nil)
}

func TestProjectsColumnsByWidth(t *testing.T) {
	s := newStyles()
	items := sampleData().Projects.Projects
	render := func(width int) string {
		lines := renderProjects(s, width, 30, items, len(items), tableViewState{sortLabel: "cost"})
		assertRowsFit(t, fmt.Sprintf("projects %d", width), lines, width, 30)
		return headerOf(t, lines, "PROJECT")
	}
	assertColumns(t, render(54), []string{"PROJECT", "SESS", "MSG", "COST"}, []string{"TOK", "SHARE", "AVG/S"})
	assertColumns(t, render(74), []string{"TOK", "COST"}, []string{"SHARE", "AVG/S"})
	assertColumns(t, render(100), []string{"TOK", "SHARE"}, []string{"AVG/S"})
	assertColumns(t, render(134), []string{"TOK", "SHARE", "AVG/S"}, nil)
}

func TestSessionsColumnsByWidth(t *testing.T) {
	s := newStyles()
	list := sampleData().Sessions
	render := func(width int) string {
		lines := renderSessions(s, width, 30, list, sessionsViewState{})
		assertRowsFit(t, fmt.Sprintf("sessions %d", width), lines, width, 30)
		return headerOf(t, lines, "TITLE")
	}
	assertColumns(t, render(54), []string{"TITLE", "STARTED", "MSG", "COST"}, []string{"PROJECT", "SHARE"})
	assertColumns(t, render(74), []string{"TITLE", "PROJECT", "STARTED", "MSG", "COST"}, []string{"SHARE"})
	assertColumns(t, render(134), []string{"PROJECT", "STARTED", "SHARE"}, nil)
}

func TestTablesFillTheirBudgetAndKeepTheCursorVisible(t *testing.T) {
	s := newStyles()
	data := sampleData()
	for _, size := range [][2]int{{54, 10}, {74, 19}, {94, 22}, {134, 34}, {194, 42}} {
		width, height := size[0], size[1]
		for _, cursor := range []int{0, 17, 39} {
			state := tableViewState{cursor: cursor, sortLabel: "cost"}
			views := map[string][]string{
				"models":   renderModels(s, width, height, data.Models.Models, 40, state),
				"tools":    renderTools(s, width, height, data.Tools.Tools, 40, state),
				"projects": renderProjects(s, width, height, data.Projects.Projects, 40, state),
				"sessions": renderSessions(s, width, height, data.Sessions, sessionsViewState{cursor: cursor}),
			}
			for name, lines := range views {
				label := fmt.Sprintf("%s %dx%d cursor %d", name, width, height, cursor)
				assertRowsFit(t, label, lines, width, height)
				// 40 rows never fit: the tab must use every row it was given.
				if len(lines) != height {
					t.Errorf("%s: used %d of %d rows", label, len(lines), height)
				}
				selected := 0
				for _, line := range lines {
					if strings.HasPrefix(plain(line), "> ") {
						selected++
					}
				}
				if selected != 1 {
					t.Errorf("%s: %d selected rows visible, want 1:\n%s", label, selected, plainLines(lines))
				}
			}
		}
	}
}

func TestTableChromeAdaptsToHeight(t *testing.T) {
	s := newStyles()
	items := sampleData().Models.Models
	state := tableViewState{sortLabel: "cost"}

	tall := plainLines(renderModels(s, 134, 34, items, 40, state))
	assertContains(t, tall, "■ Models 40", "■ Cost ~$2632.20", "■ Sessions 820", "■ Avg $/msg ~$0.00")

	medium := plainLines(renderModels(s, 94, 22, items, 40, state))
	assertNotContains(t, medium, "■")
	assertContains(t, medium, "Models 40", "Cost ~$2632.20")

	// With almost no room the headline numbers go; the table and status stay.
	tiny := renderModels(s, 74, 8, items, 40, state)
	assertRowsFit(t, "tiny models", tiny, 74, 8)
	assertNotContains(t, plainLines(tiny), "Cost ~$2632.20")
	assertContains(t, plainLines(tiny), "MODEL", "> provider/", "40 of 40 models • sort: cost • rows 1-")

	// The multi-row leader cards of the old layout are gone at every size.
	assertNotContains(t, tall+medium, "#1", "Most used", "Best $/msg")
}

func TestTableStatusFilterAndEmptyStates(t *testing.T) {
	s := newStyles()
	data := sampleData()

	typing := plainLines(renderTools(s, 100, 22, data.Tools.Tools, 40, tableViewState{filterMode: true, filterDraft: "bash", sortLabel: "runs"}))
	assertContains(t, typing, "/ bash_", "40 of 40 tools • sort: runs")

	filtered := plainLines(renderTools(s, 100, 22, nil, 40, tableViewState{filter: "zzz", sortLabel: "runs"}))
	assertContains(t, filtered, "No tools match the current filter.", "0 of 40 tools • sort: runs • filter: zzz")

	assertContains(t, plainLines(renderTools(s, 100, 22, nil, 0, tableViewState{sortLabel: "runs"})), "No tool invocation data found.")
	assertContains(t, plainLines(renderModels(s, 100, 22, nil, 0, tableViewState{})), "No assistant model usage found.")
	assertContains(t, plainLines(renderProjects(s, 100, 22, nil, 0, tableViewState{})), "No project activity found.")
	assertContains(t, plainLines(renderSessions(s, 100, 22, stats.SessionList{}, sessionsViewState{})), "No sessions in this range.", "page 1/1 • 0 of 0 sessions • sort: newest")
	assertContains(t, plainLines(renderSessions(s, 100, 22, stats.SessionList{}, sessionsViewState{filter: "x"})), "No sessions match the current filter.")

	refreshing := plainLines(renderModels(s, 100, 22, data.Models.Models, 40, tableViewState{loading: true, sortLabel: "cost"}))
	assertContains(t, refreshing, "• refreshing")
}

func TestToolsRatesAndStatusBadges(t *testing.T) {
	items := []stats.ToolEntry{
		{Name: "healthy", Invocations: 100, Successes: 100, Sessions: 4},
		{Name: "hiccup", Invocations: 100, Successes: 99, Failures: 1, Sessions: 3},
		{Name: "flaky", Invocations: 100, Successes: 50, Failures: 50, Sessions: 2},
		// 60 of these runs have no recorded result: they are neither successes
		// nor failures, so the rate is 38 of the 40 that finished.
		{Name: "pending", Invocations: 100, Successes: 38, Failures: 2, Sessions: 2},
		{Name: "idle", Invocations: 0},
	}
	text := plainLines(renderTools(newStyles(), 134, 30, items, len(items), tableViewState{sortLabel: "runs"}))
	// Headline: 287 successes of 340 finished runs.
	assertContains(t, text, "■ Runs 400", "■ Failures 53", "■ Success 84.4%", "rate is successes over finished runs")

	row := func(name string) string {
		for _, line := range strings.Split(text, "\n") {
			if strings.Contains(line, " "+name+" ") {
				return line
			}
		}
		t.Fatalf("no %q row in:\n%s", name, text)
		return ""
	}
	assertContains(t, row("healthy"), "100%", "OK")
	assertContains(t, row("hiccup"), "99%", "WARN")
	assertContains(t, row("flaky"), "50%", "HIGH")
	assertContains(t, row("pending"), "95%", "WARN")
	assertNotContains(t, row("pending"), "38%", "38.0%")
	if idle := row("idle"); strings.Count(idle, "--") < 2 {
		t.Errorf("a tool with no runs should show -- for rate and status: %q", idle)
	}
}

func TestSessionsRowsAndProvenance(t *testing.T) {
	missing := &stats.CostProvenance{Status: stats.CostMissing, Currency: "USD", MissingCount: 1}
	list := stats.SessionList{
		SourceID: "codex", CostStatus: stats.CostMissing, CostProvenance: missing, Total: 1, Page: 1, PageSize: 10,
		Sessions: []stats.SessionEntry{{
			SourceID: "codex", ID: "session-1", Title: "Unsupported\npricing", ProjectName: "proj",
			TimeCreated: testNow, MessageCount: 4, CostStatus: stats.CostMissing, CostProvenance: missing,
		}},
	}
	lines := renderSessions(newStyles(), 100, 30, list, sessionsViewState{})
	assertRowsFit(t, "sessions", lines, 100, 30)
	text := plainLines(lines)
	// Missing cost is Unknown, never a made-up $0.00; a title's line break
	// cannot add a row.
	assertContains(t, text, "Page avg Unknown", "Page max Unknown", "> Unsupported pricing", "cost: ? unknown", testNow.Local().Format("2006-01-02 15:04"))
	assertNotContains(t, text, "$0.00")

	untitled := stats.SessionList{Total: 1, Sessions: []stats.SessionEntry{{ID: "s", Title: "  "}}}
	assertContains(t, plainLines(renderSessions(newStyles(), 100, 30, untitled, sessionsViewState{})), "(untitled)")

	// The same holds when the list as a whole carries no status and only the
	// rows say their cost is unknown (a page of sessions outside the pricing
	// catalog): no $0.00 average.
	list.CostStatus, list.CostProvenance = "", nil
	assertContains(t, plainLines(renderSessions(newStyles(), 100, 30, list, sessionsViewState{})), "Page avg Unknown", "Page max Unknown")

	// Known and unknown costs on one page: the headlines cover the known ones.
	list.Total = 3
	list.Sessions = append(list.Sessions,
		stats.SessionEntry{ID: "a", Title: "priced a", TimeCreated: testNow, Cost: 10, CostStatus: stats.CostEstimatedAPIEquivalent},
		stats.SessionEntry{ID: "b", Title: "priced b", TimeCreated: testNow, Cost: 30, CostStatus: stats.CostEstimatedAPIEquivalent},
	)
	mixed := plainLines(renderSessions(newStyles(), 100, 30, list, sessionsViewState{}))
	assertContains(t, mixed, "Page avg ~$20.00", "Page max ~$30.00", "cost: ~ estimate, not billed spend · ? unknown")
}

func TestEstimatedTableCostsAreMarkedAndExplainedOnce(t *testing.T) {
	text := plainLines(renderModels(newStyles(), 100, 22, sampleData().Models.Models, 40, tableViewState{sortLabel: "cost"}))
	assertContains(t, text, "~$128.40")
	if got := strings.Count(text, "cost: ~ estimate, not billed spend"); got != 1 {
		t.Errorf("legend appears %d times, want exactly once:\n%s", got, text)
	}
	// Reported costs need no marker and no legend.
	plainCosts := plainLines(renderProjects(newStyles(), 100, 22, sampleData().Projects.Projects, 40, tableViewState{sortLabel: "cost"}))
	assertNotContains(t, plainCosts, "~$", "cost:")
}

func TestSessionsPageSizeFollowsTheTerminalHeight(t *testing.T) {
	sizes := map[[2]int]int{}
	for _, size := range frameSizes {
		m := newTestModel(size.width, size.height)
		pageSize := m.sessionsPageSize()
		sizes[[2]int{size.width, size.height}] = pageSize
		if pageSize < sessionsPageSizeMin || pageSize > sessionsPageSizeMax {
			t.Errorf("%dx%d: page size %d outside [%d, %d]", size.width, size.height, pageSize, sessionsPageSizeMin, sessionsPageSizeMax)
		}
	}
	if small, large := sizes[[2]int{80, 24}], sizes[[2]int{140, 42}]; large <= small {
		t.Errorf("a 42-row terminal pages %d sessions, a 24-row one %d; the taller one should show more", large, small)
	}

	// A page sized for the terminal needs no scrolling inside the tab.
	m := newTestModel(140, 42)
	m.activeTab = tabSessions
	m.data.Sessions.Sessions = m.data.Sessions.Sessions[:m.sessionsPageSize()]
	assertNotContains(t, plain(m.render()), "rows 1-")
}
