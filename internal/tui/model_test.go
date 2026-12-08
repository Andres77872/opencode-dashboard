package tui

import (
	"strings"
	"testing"
	"time"

	lipgloss "charm.land/lipgloss/v2"

	"opencode-dashboard/internal/stats"
)

func TestPeriodLabel(t *testing.T) {
	tests := []struct {
		name     string
		input    stats.PeriodQuery
		expected string
	}{
		{name: "preset", input: stats.PeriodQuery{Period: "7d"}, expected: "7d"},
		{name: "empty defaults to 7d", input: stats.PeriodQuery{}, expected: "7d"},
		{name: "custom open end", input: stats.PeriodQuery{From: "2026-04-01"}, expected: "2026-04-01 → now"},
		{name: "custom range", input: stats.PeriodQuery{From: "2026-04-01", To: "2026-04-15"}, expected: "2026-04-01 → 2026-04-15"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := periodLabel(tt.input); got != tt.expected {
				t.Errorf("periodLabel(%+v) = %q, want %q", tt.input, got, tt.expected)
			}
		})
	}
}

func TestValidateCustomDates(t *testing.T) {
	if _, errMsg := validateCustomDates("", ""); errMsg == "" {
		t.Error("empty from should be rejected")
	}
	if _, errMsg := validateCustomDates("2026-13-40", ""); errMsg == "" {
		t.Error("invalid from should be rejected")
	}
	if _, errMsg := validateCustomDates("2999-01-01", ""); errMsg == "" {
		t.Error("future from should be rejected")
	}
	if _, errMsg := validateCustomDates("2026-04-15", "2026-04-01"); errMsg == "" {
		t.Error("from after to should be rejected")
	}
	pq, errMsg := validateCustomDates("2026-04-01", "2026-04-15")
	if errMsg != "" {
		t.Errorf("valid range rejected: %s", errMsg)
	}
	if pq.From != "2026-04-01" || pq.To != "2026-04-15" {
		t.Errorf("unexpected pq: %+v", pq)
	}
}

func TestStatusBarSingleLine(t *testing.T) {
	// The status bar is one row at every width, however long the db path,
	// version and freshness label are.
	for _, width := range []int{minWidth, 72, 80, 100, 120, 190, 260} {
		for _, tab := range allTabs {
			m := newTestModel(width, 40)
			m.activeTab = tab.ID
			m.srcInfo.Path = "/home/someone/.local/share/opencode/a/very/long/path/to/opencode.db"
			m.lastLoaded = testNow.Add(-14 * time.Second)
			out := m.renderStatusBar()
			if h := lipgloss.Height(out); h != 1 {
				t.Errorf("width %d tab %s: status bar is %d rows", width, tab.Label, h)
			}
			if w := lipgloss.Width(out); w > width {
				t.Errorf("width %d tab %s: status bar is %d columns wide", width, tab.Label, w)
			}
			assertContains(t, plain(out), "range: 7d", "auto 60s")
		}
	}
}

func TestStatusBarAllSourcesOnOverview(t *testing.T) {
	m := newTestModel(160, 40)
	m.activeTab = tabOverview
	overview := plain(m.renderStatusBar())
	assertContains(t, overview, "src: All sources")
	assertNotContains(t, overview, "db:")

	m.activeTab = tabModels
	models := plain(m.renderStatusBar())
	assertContains(t, models, "src: Claude Code", "db: /home/someone/.claude/projects")
	assertNotContains(t, models, "All sources")
}

func TestStatusBarShowsFreshnessAndRefreshState(t *testing.T) {
	m := newTestModel(140, 40)
	m.lastLoaded = testNow.Add(-3 * time.Minute)
	assertContains(t, plain(m.renderStatusBar()), "updated 3m ago")

	m.loading = true
	assertContains(t, plain(m.renderStatusBar()), "refreshing…")

	m.loading, m.loaded = false, false
	assertContains(t, plain(m.renderStatusBar()), "updated never")
}

func TestStatusBarLayoutDoesNotReflowAsTheFreshnessLabelChanges(t *testing.T) {
	// "updated just now" and "updated 10s ago" differ in length; the left
	// side must not gain or lose a segment because of it.
	left := func(age time.Duration) string {
		m := newTestModel(80, 24)
		m.activeTab = tabModels
		m.lastLoaded = testNow.Add(-age)
		bar := plain(m.renderStatusBar())
		return strings.TrimSpace(bar[:strings.Index(bar, "auto 60s")])
	}
	if a, b := left(0), left(12*time.Second); a != b {
		t.Errorf("status bar reflowed with the freshness label:\n%q\n%q", a, b)
	}
}

func TestStatusBarFlagsAnUnavailableSource(t *testing.T) {
	m := newTestModel(140, 40)
	m.activeTab = tabDaily
	m.srcInfo.Available = false
	assertContains(t, plain(m.renderStatusBar()), "unavailable")
	// The Overview and Quotas tabs do not depend on the selected source.
	m.activeTab = tabOverview
	assertNotContains(t, plain(m.renderStatusBar()), "unavailable")
}

func TestIndexOfPreset(t *testing.T) {
	if indexOfPreset("7d") != 6 {
		t.Errorf("indexOfPreset(7d) = %d, want 6", indexOfPreset("7d"))
	}
	if indexOfPreset("nope") != -1 {
		t.Errorf("indexOfPreset(nope) = %d, want -1", indexOfPreset("nope"))
	}
}

func TestPeriodPickerUsesCanonicalStatsCatalog(t *testing.T) {
	want := stats.SupportedPeriodPresets()
	if len(periodPresets) != len(want) {
		t.Fatalf("periodPresets = %v, want %v", periodPresets, want)
	}
	for index, preset := range want {
		if periodPresets[index] != preset {
			t.Fatalf("periodPresets[%d] = %q, want %q", index, periodPresets[index], preset)
		}
		if periodPresetLabels[preset] == "" {
			t.Errorf("canonical preset %q has no TUI label", preset)
		}
	}
}

func TestNextDailyMetric(t *testing.T) {
	tests := []struct {
		name     string
		input    dailyMetric
		expected dailyMetric
	}{
		{name: "cost cycles to sessions", input: dailyMetricCost, expected: dailyMetricSessions},
		{name: "sessions cycles to messages", input: dailyMetricSessions, expected: dailyMetricMessages},
		{name: "messages cycles to requests", input: dailyMetricMessages, expected: dailyMetricRequests},
		{name: "requests cycles to tokens", input: dailyMetricRequests, expected: dailyMetricTokens},
		{name: "tokens cycles to cost", input: dailyMetricTokens, expected: dailyMetricCost},
		{name: "unknown defaults to cost", input: dailyMetric("unknown"), expected: dailyMetricCost},
		{name: "empty defaults to cost", input: dailyMetric(""), expected: dailyMetricCost},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := nextDailyMetric(tt.input)
			if result != tt.expected {
				t.Errorf("nextDailyMetric(%q) = %q, want %q", tt.input, result, tt.expected)
			}
		})
	}
}

func TestNextSessionSort(t *testing.T) {
	tests := []struct {
		name     string
		input    stats.SessionSortMode
		expected stats.SessionSortMode
	}{
		{name: "newest cycles to oldest", input: stats.SessionSortNewest, expected: stats.SessionSortOldest},
		{name: "oldest cycles to cost", input: stats.SessionSortOldest, expected: stats.SessionSortCost},
		{name: "cost cycles to messages", input: stats.SessionSortCost, expected: stats.SessionSortMessages},
		{name: "messages cycles to newest", input: stats.SessionSortMessages, expected: stats.SessionSortNewest},
		{name: "unknown defaults to newest", input: stats.SessionSortMode("unknown"), expected: stats.SessionSortNewest},
		{name: "empty defaults to newest", input: stats.SessionSortMode(""), expected: stats.SessionSortNewest},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := nextSessionSort(tt.input)
			if result != tt.expected {
				t.Errorf("nextSessionSort(%q) = %q, want %q", tt.input, result, tt.expected)
			}
		})
	}
}

func TestNextModelSort(t *testing.T) {
	tests := []struct {
		name     string
		input    modelSortMode
		expected modelSortMode
	}{
		{name: "cost cycles to messages", input: modelSortCost, expected: modelSortMessages},
		{name: "messages cycles to sessions", input: modelSortMessages, expected: modelSortSessions},
		{name: "sessions cycles to name", input: modelSortSessions, expected: modelSortName},
		{name: "name cycles to cost", input: modelSortName, expected: modelSortCost},
		{name: "unknown defaults to cost", input: modelSortMode("unknown"), expected: modelSortCost},
		{name: "empty defaults to cost", input: modelSortMode(""), expected: modelSortCost},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := nextModelSort(tt.input)
			if result != tt.expected {
				t.Errorf("nextModelSort(%q) = %q, want %q", tt.input, result, tt.expected)
			}
		})
	}
}

func TestNextToolSort(t *testing.T) {
	tests := []struct {
		name     string
		input    toolSortMode
		expected toolSortMode
	}{
		{name: "runs cycles to errors", input: toolSortRuns, expected: toolSortErrors},
		{name: "errors cycles to success", input: toolSortErrors, expected: toolSortSuccess},
		{name: "success cycles to sessions", input: toolSortSuccess, expected: toolSortSessions},
		{name: "sessions cycles to name", input: toolSortSessions, expected: toolSortName},
		{name: "name cycles to runs", input: toolSortName, expected: toolSortRuns},
		{name: "unknown defaults to runs", input: toolSortMode("unknown"), expected: toolSortRuns},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := nextToolSort(tt.input)
			if result != tt.expected {
				t.Errorf("nextToolSort(%q) = %q, want %q", tt.input, result, tt.expected)
			}
		})
	}
}

func TestNextProjectSort(t *testing.T) {
	tests := []struct {
		name     string
		input    projectSortMode
		expected projectSortMode
	}{
		{name: "cost cycles to messages", input: projectSortCost, expected: projectSortMessages},
		{name: "messages cycles to sessions", input: projectSortMessages, expected: projectSortSessions},
		{name: "sessions cycles to name", input: projectSortSessions, expected: projectSortName},
		{name: "name cycles to cost", input: projectSortName, expected: projectSortCost},
		{name: "unknown defaults to cost", input: projectSortMode("unknown"), expected: projectSortCost},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := nextProjectSort(tt.input)
			if result != tt.expected {
				t.Errorf("nextProjectSort(%q) = %q, want %q", tt.input, result, tt.expected)
			}
		})
	}
}

func TestHasNextSessionPage(t *testing.T) {
	tests := []struct {
		name     string
		list     stats.SessionList
		expected bool
	}{
		{
			name:     "no more pages when total equals current",
			list:     stats.SessionList{Total: 20, Page: 1, PageSize: 20},
			expected: false,
		},
		{
			name:     "has next page",
			list:     stats.SessionList{Total: 100, Page: 1, PageSize: 20},
			expected: true,
		},
		{
			name:     "last page no next",
			list:     stats.SessionList{Total: 100, Page: 5, PageSize: 20},
			expected: false,
		},
		{
			name:     "partial last page no next",
			list:     stats.SessionList{Total: 25, Page: 2, PageSize: 20},
			expected: false,
		},
		{
			name:     "page 2 with more remaining",
			list:     stats.SessionList{Total: 100, Page: 2, PageSize: 20},
			expected: true,
		},
		{
			name:     "zero total",
			list:     stats.SessionList{Total: 0, Page: 1, PageSize: 20},
			expected: false,
		},
		{
			name:     "zero page size returns false",
			list:     stats.SessionList{Total: 100, Page: 1, PageSize: 0},
			expected: false,
		},
		{
			name:     "negative page size returns false",
			list:     stats.SessionList{Total: 100, Page: 1, PageSize: -10},
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := hasNextSessionPage(tt.list)
			if result != tt.expected {
				t.Errorf("hasNextSessionPage(%v) = %v, want %v", tt.list, result, tt.expected)
			}
		})
	}
}

func TestFilterModels(t *testing.T) {
	items := []stats.ModelEntry{
		{ModelID: "gpt-4", ProviderID: "openai", Cost: 10.0},
		{ModelID: "gpt-3.5-turbo", ProviderID: "openai", Cost: 5.0},
		{ModelID: "claude-3", ProviderID: "anthropic", Cost: 8.0},
		{ModelID: "gemini-pro", ProviderID: "google", Cost: 3.0},
	}

	tests := []struct {
		name     string
		filter   string
		expected []stats.ModelEntry
	}{
		{
			name:     "empty filter returns all",
			filter:   "",
			expected: items,
		},
		{
			name:   "filter by model id",
			filter: "gpt",
			expected: []stats.ModelEntry{
				{ModelID: "gpt-4", ProviderID: "openai", Cost: 10.0},
				{ModelID: "gpt-3.5-turbo", ProviderID: "openai", Cost: 5.0},
			},
		},
		{
			name:   "filter by provider",
			filter: "anthropic",
			expected: []stats.ModelEntry{
				{ModelID: "claude-3", ProviderID: "anthropic", Cost: 8.0},
			},
		},
		{
			name:   "case insensitive",
			filter: "GPT",
			expected: []stats.ModelEntry{
				{ModelID: "gpt-4", ProviderID: "openai", Cost: 10.0},
				{ModelID: "gpt-3.5-turbo", ProviderID: "openai", Cost: 5.0},
			},
		},
		{
			name:     "no match returns empty",
			filter:   "unknown",
			expected: []stats.ModelEntry{},
		},
		{
			name:   "whitespace trimmed",
			filter: "  gpt  ",
			expected: []stats.ModelEntry{
				{ModelID: "gpt-4", ProviderID: "openai", Cost: 10.0},
				{ModelID: "gpt-3.5-turbo", ProviderID: "openai", Cost: 5.0},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := filterModels(items, tt.filter)

			if len(result) != len(tt.expected) {
				t.Errorf("filterModels(%q) returned %d items, want %d", tt.filter, len(result), len(tt.expected))
				return
			}

			for i, got := range result {
				want := tt.expected[i]
				if got.ModelID != want.ModelID || got.ProviderID != want.ProviderID {
					t.Errorf("filterModels(%q)[%d] = {ModelID:%q, ProviderID:%q}, want {ModelID:%q, ProviderID:%q}",
						tt.filter, i, got.ModelID, got.ProviderID, want.ModelID, want.ProviderID)
				}
			}
		})
	}
}

func TestFilterTools(t *testing.T) {
	items := []stats.ToolEntry{
		{Name: "bash", Invocations: 100},
		{Name: "read", Invocations: 50},
		{Name: "write", Invocations: 30},
		{Name: "glob", Invocations: 20},
	}

	tests := []struct {
		name     string
		filter   string
		expected []stats.ToolEntry
	}{
		{
			name:     "empty filter returns all",
			filter:   "",
			expected: items,
		},
		{
			name:   "filter by name",
			filter: "read",
			expected: []stats.ToolEntry{
				{Name: "read", Invocations: 50},
			},
		},
		{
			name:   "partial match",
			filter: "w",
			expected: []stats.ToolEntry{
				{Name: "write", Invocations: 30},
			},
		},
		{
			name:     "case insensitive",
			filter:   "BASH",
			expected: []stats.ToolEntry{{Name: "bash", Invocations: 100}},
		},
		{
			name:     "no match",
			filter:   "unknown",
			expected: []stats.ToolEntry{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := filterTools(items, tt.filter)

			if len(result) != len(tt.expected) {
				t.Errorf("filterTools(%q) returned %d items, want %d", tt.filter, len(result), len(tt.expected))
				return
			}

			for i, got := range result {
				want := tt.expected[i]
				if got.Name != want.Name {
					t.Errorf("filterTools(%q)[%d].Name = %q, want %q", tt.filter, i, got.Name, want.Name)
				}
			}
		})
	}
}

func TestFilterProjects(t *testing.T) {
	items := []stats.ProjectEntry{
		{ProjectID: "proj-123", ProjectName: "opencode-dashboard", Cost: 10.0},
		{ProjectID: "proj-456", ProjectName: "my-app", Cost: 5.0},
		{ProjectID: "proj-789", ProjectName: "another-project", Cost: 8.0},
	}

	tests := []struct {
		name     string
		filter   string
		expected []stats.ProjectEntry
	}{
		{
			name:     "empty filter returns all",
			filter:   "",
			expected: items,
		},
		{
			name:   "filter by project name",
			filter: "opencode",
			expected: []stats.ProjectEntry{
				{ProjectID: "proj-123", ProjectName: "opencode-dashboard", Cost: 10.0},
			},
		},
		{
			name:   "filter by project id",
			filter: "proj-456",
			expected: []stats.ProjectEntry{
				{ProjectID: "proj-456", ProjectName: "my-app", Cost: 5.0},
			},
		},
		{
			name:   "partial id match",
			filter: "proj",
			expected: []stats.ProjectEntry{
				{ProjectID: "proj-123", ProjectName: "opencode-dashboard", Cost: 10.0},
				{ProjectID: "proj-456", ProjectName: "my-app", Cost: 5.0},
				{ProjectID: "proj-789", ProjectName: "another-project", Cost: 8.0},
			},
		},
		{
			name:     "no match",
			filter:   "unknown",
			expected: []stats.ProjectEntry{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := filterProjects(items, tt.filter)

			if len(result) != len(tt.expected) {
				t.Errorf("filterProjects(%q) returned %d items, want %d", tt.filter, len(result), len(tt.expected))
				return
			}

			for i, got := range result {
				want := tt.expected[i]
				if got.ProjectID != want.ProjectID || got.ProjectName != want.ProjectName {
					t.Errorf("filterProjects(%q)[%d] = {ProjectID:%q, ProjectName:%q}, want {ProjectID:%q, ProjectName:%q}",
						tt.filter, i, got.ProjectID, got.ProjectName, want.ProjectID, want.ProjectName)
				}
			}
		})
	}
}

func TestTrimTrailingRune(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{name: "simple trim", input: "hello", expected: "hell"},
		{name: "single char", input: "x", expected: ""},
		{name: "empty string", input: "", expected: ""},
		{name: "unicode char", input: "héllo", expected: "héll"},
		{name: "emoji", input: "hello🌍", expected: "hello"},
		{name: "multi-byte char", input: "test中", expected: "test"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := trimTrailingRune(tt.input)
			if result != tt.expected {
				t.Errorf("trimTrailingRune(%q) = %q, want %q", tt.input, result, tt.expected)
			}
		})
	}
}

// === Parity Verification Tests ===

func TestLoadAggregateCmdNilRegistry(t *testing.T) {
	msg := loadAggregateCmd(nil, stats.PeriodQuery{Period: "7d"}, 7)()
	agg, ok := msg.(aggregateLoadedMsg)
	if !ok {
		t.Fatalf("expected aggregateLoadedMsg, got %T", msg)
	}
	if agg.err == nil {
		t.Error("nil registry should produce an error")
	}
	if agg.seq != 7 {
		t.Errorf("aggregate result lost its sequence number: %d", agg.seq)
	}
}

func TestTabRowHasBackground(t *testing.T) {
	s := newStyles()
	rendered := s.TabRow.Render("test")
	if !strings.Contains(rendered, "\x1b[") {
		t.Error("TabRow style must have ANSI styling (background color) to prevent terminal bg leak")
	}
}

func TestAppStyleHeightFillsViewport(t *testing.T) {
	s := newStyles()
	width := 120
	height := 36
	rendered := s.App.Width(width).Height(height).Render("content")
	if lipgloss.Height(rendered) != height {
		t.Errorf("App style with Height(%d) should render %d lines, got %d", height, height, lipgloss.Height(rendered))
	}
	if lipgloss.Width(rendered) != width {
		t.Errorf("App style with Width(%d) should render %d columns, got %d", width, width, lipgloss.Width(rendered))
	}
}

func TestPlaceWhitespaceBackground(t *testing.T) {
	bgStyle := lipgloss.NewStyle().Background(lipgloss.Color("#171A1F"))
	box := lipgloss.NewStyle().Render("centered")
	placed := lipgloss.Place(40, 10, lipgloss.Center, lipgloss.Center, box,
		lipgloss.WithWhitespaceStyle(bgStyle))
	if lipgloss.Height(placed) != 10 {
		t.Errorf("Place with height 10 should render 10 lines, got %d", lipgloss.Height(placed))
	}
	if lipgloss.Width(placed) != 40 {
		t.Errorf("Place with width 40 should render 40 columns, got %d", lipgloss.Width(placed))
	}
	if !strings.Contains(placed, "\x1b[") {
		t.Error("Place with WithWhitespaceStyle must have ANSI styling for whitespace background")
	}
}

func TestBodyPanelFillsTheContentWidth(t *testing.T) {
	// The panel spans the full content width (terminal minus the App padding),
	// leaving no unpainted gap beside it.
	for _, size := range frameSizes {
		m := newTestModel(size.width, size.height)
		body := m.renderBody(m.bodyHeight())
		if got := lipgloss.Width(body); got != size.width-2 {
			t.Errorf("%dx%d: body is %d columns wide, want %d", size.width, size.height, got, size.width-2)
		}
		if got := lipgloss.Height(body); got != m.bodyHeight() {
			t.Errorf("%dx%d: body is %d rows, want %d", size.width, size.height, got, m.bodyHeight())
		}
		if !strings.Contains(body, "\x1b[") {
			t.Error("body must carry ANSI styling (background colour) to prevent terminal bg leak")
		}
	}
}

func TestBorderedStylesPaintOwnBorderBackground(t *testing.T) {
	s := newStyles()
	tests := []struct {
		name     string
		rendered string
	}{
		{name: "Panel", rendered: s.Panel.Render("content")},
		{name: "MetricCard", rendered: s.MetricCard.Render("content")},
		{name: "OverlayPanel", rendered: s.OverlayPanel.Render("content")},
		{name: "HelpPanel", rendered: s.HelpPanel.Render("content")},
		{name: "EmptyState", rendered: s.EmptyState.Render("content")},
		{name: "TabActive", rendered: s.TabActive.Render("Overview")},
		{name: "TabInactive", rendered: s.TabInactive.Render("Overview")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			borderLine := firstBorderLine(tt.rendered)
			if borderLine == "" {
				t.Fatalf("%s should render at least one visible border line", tt.name)
			}

			glyphIndex := strings.IndexFunc(borderLine, isBorderGlyph)
			if glyphIndex == -1 {
				t.Fatalf("%s should render visible border glyphs", tt.name)
			}

			prefix := borderLine[:glyphIndex]
			if !hasExplicitBackgroundANSI(prefix) {
				t.Errorf("%s border glyphs must include explicit background ANSI before the first border rune to avoid terminal background bleed; line=%q", tt.name, borderLine)
			}
		})
	}
}

func firstBorderLine(rendered string) string {
	for _, line := range strings.Split(rendered, "\n") {
		if strings.IndexFunc(line, isBorderGlyph) != -1 {
			return line
		}
	}
	return ""
}

func isBorderGlyph(r rune) bool {
	switch r {
	case '╭', '╮', '╰', '╯', '│', '─', '━', '┌', '┐', '└', '┘', '├', '┤', '┬', '┴', '┼', '║', '═', '╔', '╗', '╚', '╝', '╠', '╣', '╦', '╩', '╬':
		return true
	default:
		return false
	}
}

func hasExplicitBackgroundANSI(segment string) bool {
	return strings.Contains(segment, "[48;") ||
		strings.Contains(segment, ";48;") ||
		strings.Contains(segment, "[40m") ||
		strings.Contains(segment, ";40m") ||
		strings.Contains(segment, "[41m") ||
		strings.Contains(segment, ";41m") ||
		strings.Contains(segment, "[42m") ||
		strings.Contains(segment, ";42m") ||
		strings.Contains(segment, "[43m") ||
		strings.Contains(segment, ";43m") ||
		strings.Contains(segment, "[44m") ||
		strings.Contains(segment, ";44m") ||
		strings.Contains(segment, "[45m") ||
		strings.Contains(segment, ";45m") ||
		strings.Contains(segment, "[46m") ||
		strings.Contains(segment, ";46m") ||
		strings.Contains(segment, "[47m") ||
		strings.Contains(segment, ";47m") ||
		strings.Contains(segment, "[100m") ||
		strings.Contains(segment, ";100m") ||
		strings.Contains(segment, "[101m") ||
		strings.Contains(segment, ";101m") ||
		strings.Contains(segment, "[102m") ||
		strings.Contains(segment, ";102m") ||
		strings.Contains(segment, "[103m") ||
		strings.Contains(segment, ";103m") ||
		strings.Contains(segment, "[104m") ||
		strings.Contains(segment, ";104m") ||
		strings.Contains(segment, "[105m") ||
		strings.Contains(segment, ";105m") ||
		strings.Contains(segment, "[106m") ||
		strings.Contains(segment, ";106m") ||
		strings.Contains(segment, "[107m") ||
		strings.Contains(segment, ";107m")
}
