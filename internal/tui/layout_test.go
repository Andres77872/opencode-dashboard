package tui

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	lipgloss "charm.land/lipgloss/v2"
)

// frameSizes is the size matrix every tab must hold in: the smallest common
// terminal, two everyday sizes, a large one, plus the supported minimum.
var frameSizes = []struct{ width, height int }{
	{80, 24}, {100, 30}, {140, 42}, {200, 50}, {minWidth, minHeight}, {120, 18}, {72, 40},
}

// assertFrameFits checks the two promises of render: never taller than the
// terminal and never a row wider than it.
func assertFrameFits(t *testing.T, m *model, label string) string {
	t.Helper()
	frame := m.render()
	if got := lipgloss.Height(frame); got > m.height {
		t.Errorf("%s: frame is %d rows, terminal has %d:\n%s", label, got, m.height, plain(frame))
	}
	for i, line := range strings.Split(frame, "\n") {
		if got := lipgloss.Width(line); got > m.width {
			t.Errorf("%s: row %d is %d columns wide, terminal has %d: %q", label, i+1, got, m.width, plain(line))
		}
	}
	return frame
}

func lastRow(frame string) string {
	rows := strings.Split(strings.TrimRight(plain(frame), "\n"), "\n")
	return rows[len(rows)-1]
}

func TestEveryTabFitsEveryTerminalSize(t *testing.T) {
	for _, size := range frameSizes {
		for _, tab := range allTabs {
			label := fmt.Sprintf("%dx%d %s", size.width, size.height, tab.Label)
			t.Run(label, func(t *testing.T) {
				m := newTestModel(size.width, size.height)
				m.activeTab = tab.ID
				frame := assertFrameFits(t, m, label)
				if got := lipgloss.Height(frame); got != size.height {
					t.Errorf("frame is %d rows; it must fill all %d", got, size.height)
				}
				// The footer is the last row, so it can never scroll away.
				if footer := lastRow(frame); !strings.Contains(footer, "? help") || !strings.Contains(footer, "q quit") {
					t.Errorf("footer is not the last row: %q\n%s", footer, plain(frame))
				}
				if !strings.Contains(plain(frame), fmt.Sprintf("%d ", tab.Index)) {
					t.Errorf("tab bar missing from frame:\n%s", plain(frame))
				}
			})
		}
	}
}

func TestFrameFitsInEveryTransientState(t *testing.T) {
	states := map[string]func(m *model){
		"filter prompt": func(m *model) {
			m.filterMode = true
			if state := m.activeFilterState(); state != nil {
				state.filterDraft = "a filter that is being typed right now"
			}
		},
		"error banner": func(m *model) {
			m.loadErr = errors.New("database is locked: a rather long driver message that goes on and on and on and on and on and on and on and on")
			m.aggErr = m.loadErr
		},
		"refreshing":     func(m *model) { m.loading, m.aggLoading, m.quotas.loading = true, true, true },
		"help":           func(m *model) { m.helpVisible = true },
		"period presets": func(m *model) { m.openPeriodPicker() },
		"period custom": func(m *model) {
			m.openPeriodPicker()
			m.periodPicker.mode = periodPickerCustom
			m.periodPicker.err = "from date cannot be in the future"
		},
		"source picker":  func(m *model) { m.openSourcePicker() },
		"notice":         func(m *model) { m.notice = webHint },
		"nothing loaded": func(m *model) { m.loaded, m.aggLoaded, m.quotas.loaded = false, false, false },
		"load failed": func(m *model) {
			m.loaded, m.aggLoaded = false, false
			m.loadErr, m.aggErr = errSourceUnavailable, errSourceUnavailable
		},
		"empty data":       func(m *model) { m.data = dashboardData{}; m.quotas.resp.Providers = nil },
		"no quota service": func(m *model) { m.opts.Quotas = nil; m.quotas = quotaState{} },
		"custom range":     func(m *model) { m.period.Period, m.period.From, m.period.To = "", "2026-01-01", "2026-06-30" },
		"cursor at end": func(m *model) {
			m.models.cursor, m.tools.cursor, m.projects.cursor, m.sessions.cursor = 39, 39, 39, 49
			m.dailyCursor = 0
			m.quotas.scroll = 1 << 20
		},
	}
	for name, setup := range states {
		for _, size := range frameSizes {
			for _, tab := range allTabs {
				m := newTestModel(size.width, size.height)
				m.activeTab = tab.ID
				setup(m)
				frame := assertFrameFits(t, m, fmt.Sprintf("%s %dx%d %s", name, size.width, size.height, tab.Label))
				if got := lipgloss.Height(frame); got != size.height {
					t.Errorf("%s %dx%d %s: frame is %d rows, want %d", name, size.width, size.height, tab.Label, got, size.height)
				}
			}
		}
	}
}

func TestErrorBannerTakesItsRowFromTheBody(t *testing.T) {
	m := newTestModel(100, 30)
	m.activeTab = tabModels
	before := m.bodyHeight()
	m.loadErr = errors.New("disk I/O error")
	if got := m.bodyHeight(); got != before-1 {
		t.Fatalf("body height with banner = %d, want %d", got, before-1)
	}
	frame := plain(assertFrameFits(t, m, "banner"))
	assertContains(t, frame, "ERROR disk I/O error", "q quit")
	if !strings.HasPrefix(strings.TrimSpace(strings.Split(frame, "\n")[0]), "ERROR") {
		t.Errorf("banner is not the first row:\n%s", frame)
	}
}

func TestTerminalBelowMinimumShowsAMessageInsteadOfABrokenFrame(t *testing.T) {
	for _, size := range []struct{ width, height int }{{40, 10}, {minWidth - 1, 30}, {100, minHeight - 1}} {
		// Through Update, as the terminal reports it: the real size must survive.
		m := newTestModel(100, 30)
		m.Update(windowSize(size.width, size.height))
		frame := assertFrameFits(t, m, fmt.Sprintf("%dx%d", size.width, size.height))
		assertContains(t, plain(frame), "Terminal too small", fmt.Sprintf("(%dx%d)", size.width, size.height))
		for _, k := range []string{"7", "j", "?", "S", "esc", "T", "esc", "r"} {
			press(t, m, k)
			assertFrameFits(t, m, fmt.Sprintf("%dx%d after %q", size.width, size.height, k))
		}
	}
}

func TestShortTerminalsUseTheOneRowTabStrip(t *testing.T) {
	short := newTestModel(80, 24)
	if !short.compactTabs() || lipgloss.Height(short.renderTabs()) != 1 {
		t.Errorf("80x24 tab bar is %d rows, want the one-row strip", lipgloss.Height(short.renderTabs()))
	}
	tall := newTestModel(100, 30)
	if tall.compactTabs() || lipgloss.Height(tall.renderTabs()) != tall.tabsHeight() {
		t.Errorf("100x30 tab bar is %d rows, want %d", lipgloss.Height(tall.renderTabs()), tall.tabsHeight())
	}
	narrow := newTestModel(72, 40)
	if !narrow.compactTabs() {
		t.Error("a 72-column terminal cannot hold bordered tabs and must use the strip")
	}
	// Every tab stays reachable in the strip, down to the minimum width.
	for _, width := range []int{minWidth, 70, 80} {
		strip := plain(newTestModel(width, 24).renderTabs())
		for _, tab := range allTabs {
			if !strings.Contains(strip, fmt.Sprintf("%d %s", tab.Index, tab.ShortLabel)) {
				t.Errorf("width %d: tab %q missing from strip %q", width, tab.ShortLabel, strip)
			}
		}
	}
}

func TestTabBarUsesFullLabelsWhenTheyFit(t *testing.T) {
	tests := []struct {
		width, height int
		full          bool
	}{
		{200, 50, true}, {100, 30, true}, {90, 30, true}, // bordered tabs
		{88, 30, false}, {80, 30, false},
		{120, 18, true}, {80, 24, true}, {76, 24, true}, // one-row strip
		{75, 24, false}, {72, 40, false}, {minWidth, minHeight, false},
	}
	for _, tt := range tests {
		m := newTestModel(tt.width, tt.height)
		for _, active := range []tabID{tabOverview, tabQuotas} {
			m.activeTab = active
			bar := m.renderTabs()
			if got := lipgloss.Width(bar); got > tt.width {
				t.Errorf("%dx%d: tab bar is %d columns wide", tt.width, tt.height, got)
			}
			text := plain(bar)
			for _, tab := range allTabs {
				label := fmt.Sprintf("%d %s ", tab.Index, tab.ShortLabel)
				if tt.full {
					label = fmt.Sprintf("%d %s ", tab.Index, tab.Label)
				}
				if !strings.Contains(text+" ", label) {
					t.Errorf("%dx%d: tab bar %q is missing %q", tt.width, tt.height, text, label)
				}
			}
		}
	}
}

func TestKPIStripGivesUpWholeNumbersNotHalfLabels(t *testing.T) {
	s := newStyles()
	items := []kpi{{"Sessions", "116"}, {"Messages", "19.3k"}, {"Requests", "18.6k"}, {"Tokens", "2.6b"}, {"Active", "3/5"}}
	for width := 8; width <= 90; width++ {
		lines := renderKPIs(s, width, false, items)
		if len(lines) != 1 || lipgloss.Width(lines[0]) > width {
			t.Fatalf("width %d: strip = %q", width, plainLines(lines))
		}
		text := plain(lines[0])
		if width < 12 {
			continue // not even the first number fits; it is cut
		}
		// Whatever is shown is shown whole: the strip ends on a complete value.
		ok := false
		for _, item := range items {
			ok = ok || strings.HasSuffix(text, item.label+" "+item.value)
		}
		if !ok {
			t.Errorf("width %d: strip ends mid-item: %q", width, text)
		}
	}
	for width, want := range map[int]string{
		81: "Sessions 116  ·  Messages 19.3k  ·  Requests 18.6k  ·  Tokens 2.6b  ·  Active 3/5",
		74: "Sessions 116 · Messages 19.3k · Requests 18.6k · Tokens 2.6b · Active 3/5", // separators tighten first
		70: "Sessions 116  ·  Messages 19.3k  ·  Requests 18.6k  ·  Tokens 2.6b",        // then the last number goes
		54: "Sessions 116  ·  Messages 19.3k  ·  Requests 18.6k",
	} {
		if got := plainLines(renderKPIs(s, width, false, items)); got != want {
			t.Errorf("%d columns: %q, want %q", width, got, want)
		}
	}
}

func TestStackBlocksLetsABlockRefitItself(t *testing.T) {
	six := []string{"a", "b", "c", "d", "e", "f"}
	head := block{lines: []string{"head"}}

	refit := block{lines: six, drop: 1, min: 2, fit: func(rows int) []string {
		return []string{fmt.Sprintf("laid out for %d rows", rows)}
	}}
	if got, want := joined(stackBlocks(5, head, refit)), "head\n\nlaid out for 3 rows"; got != want {
		t.Errorf("refit block = %q, want %q", got, want)
	}
	// With room for all of it the block is left alone.
	if got := stackBlocks(8, head, refit); len(got) != 8 || got[2] != "a" {
		t.Errorf("a block that fits must not be refitted: %q", got)
	}
	// A fit that ignores its budget is cut to it rather than trusted.
	greedy := block{lines: six, drop: 1, min: 2, fit: func(int) []string { return six }}
	if got, want := joined(stackBlocks(5, head, greedy)), "head\n\na\nb\nc"; got != want {
		t.Errorf("greedy block = %q, want %q", got, want)
	}
	// Required blocks refit too, once nothing expendable is left.
	required := block{lines: six, min: 2, fit: func(rows int) []string { return six[:rows-1] }}
	if got, want := joined(stackBlocks(4, head, required)), "head\n\na"; got != want {
		t.Errorf("required block = %q, want %q", got, want)
	}
}

func TestStackBlocksStacksStatusStripsWithoutAGap(t *testing.T) {
	table := block{lines: []string{"table", "row"}}
	quotas := block{lines: []string{"quotas"}, strip: true, drop: 1}
	activity := block{lines: []string{"activity"}, strip: true, drop: 3}
	detail := block{lines: []string{"detail", "more"}, drop: 4}

	if got, want := joined(stackBlocks(20, table, quotas, activity, detail)), "table\nrow\n\nquotas\nactivity\n\ndetail\nmore"; got != want {
		t.Errorf("strips = %q, want %q", got, want)
	}
	// A strip on its own keeps the usual blank rows around it.
	if got, want := joined(stackBlocks(20, table, activity, detail)), "table\nrow\n\nactivity\n\ndetail\nmore"; got != want {
		t.Errorf("lone strip = %q, want %q", got, want)
	}
	// The missing gap is not counted against the height either: this is
	// exactly eight rows.
	if got := stackBlocks(8, table, quotas, activity, detail); len(got) != 8 || got[len(got)-1] != "more" {
		t.Errorf("an exact fit lost rows: %q", got)
	}
}

func TestStackBlocksDropsTheMostExpendableFirst(t *testing.T) {
	rows := func(prefix string, n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = fmt.Sprintf("%s%d", prefix, i)
		}
		return out
	}
	blocks := []block{
		{lines: rows("required", 2)},
		{lines: rows("nice", 1), drop: 1},
		{lines: rows("detail", 6), drop: 3, min: 3},
		{lines: rows("legend", 1), drop: 2},
		{lines: nil, drop: 1}, // empty blocks take no row and no separator
	}

	all := joined(stackBlocks(40, blocks...))
	assertContains(t, all, "required1", "nice0", "detail5", "legend0")
	if got := len(stackBlocks(40, blocks...)); got != 2+1+6+1+3 {
		t.Errorf("unconstrained stack = %d rows, want 13 (10 rows + 3 separators)", got)
	}

	// 11 rows: the shrinkable detail block gives up two rows, nothing is dropped.
	shrunk := joined(stackBlocks(11, blocks...))
	assertContains(t, shrunk, "detail3", "legend0", "nice0")
	assertNotContains(t, shrunk, "detail4")

	// 7 rows: detail (most expendable) goes entirely before the legend does.
	tight := stackBlocks(7, blocks...)
	assertContains(t, joined(tight), "required1", "nice0", "legend0")
	assertNotContains(t, joined(tight), "detail")

	// 3 rows: only what is required survives, and never more than asked.
	minimal := stackBlocks(3, blocks...)
	assertContains(t, joined(minimal), "required0", "required1")
	assertNotContains(t, joined(minimal), "legend", "detail")
	for height := 0; height < 14; height++ {
		if got := len(stackBlocks(height, blocks...)); got > height {
			t.Errorf("stackBlocks(%d) returned %d rows", height, got)
		}
	}
}

func TestFitColumnsDropsOptionalColumnsBeforeSqueezingTheName(t *testing.T) {
	cols := []tableColumn[int]{
		{title: "NAME"},
		{title: "A", width: 8},
		{title: "B", width: 10, from: 60},
		{title: "C", width: 12, from: 90},
	}
	titles := func(width int) string {
		var out []string
		for _, c := range fitColumns(cols, width) {
			out = append(out, c.title)
		}
		return strings.Join(out, ",")
	}
	if got := titles(120); got != "NAME,A,B,C" {
		t.Errorf("wide columns = %s", got)
	}
	if got := titles(80); got != "NAME,A,B" {
		t.Errorf("80-column columns = %s, want C hidden below its threshold", got)
	}
	if got := titles(40); got != "NAME,A" {
		t.Errorf("40-column columns = %s", got)
	}
	// B's threshold (60) is met at 34?? No: it is hidden; at exactly 60 it
	// shows only while the name column keeps its minimum width.
	for _, width := range []int{30, 40, 60, 61, 90, 200} {
		fitted := fitColumns(cols, width)
		total := tableRowPrefix + len(fitted) - 1
		for _, c := range fitted {
			total += c.width
		}
		if total > width && width >= 34 {
			t.Errorf("width %d: columns need %d", width, total)
		}
		if width >= 34 && fitted[0].width < tableFlexMin {
			t.Errorf("width %d: name column squeezed to %d", width, fitted[0].width)
		}
	}
}

func TestFitLinesFlattensClipsAndTruncates(t *testing.T) {
	got := fitLines([]string{"one\ntwo", strings.Repeat("x", 50), "four", "five"}, 10, 4)
	if len(got) != 4 || got[0] != "one" || got[1] != "two" || got[3] != "four" {
		t.Fatalf("fitLines = %q", got)
	}
	if lipgloss.Width(got[2]) != 10 {
		t.Errorf("long row is %d columns, want 10", lipgloss.Width(got[2]))
	}
	if fitLines([]string{"a"}, 10, 0) != nil {
		t.Error("zero height must yield no rows")
	}
}

func TestWrapWords(t *testing.T) {
	text := `Run "opencode-dashboard claude-statusline --install" and then send one message in Claude Code.`
	lines := wrapWords(text, 40, 3)
	if len(lines) != 3 {
		t.Fatalf("wrapWords = %d rows %q, want 3", len(lines), lines)
	}
	for _, line := range lines {
		if lipgloss.Width(line) > 40 {
			t.Errorf("row %q is wider than 40", line)
		}
	}
	assertContains(t, strings.Join(lines, " "), "claude-statusline --install")
	if got := wrapWords(text, 40, 1); len(got) != 1 || !strings.HasSuffix(got[0], "…") {
		t.Errorf("one-row wrap = %q, want a single ellipsised row", got)
	}
	if got := wrapWords("short", 40, 3); len(got) != 1 || got[0] != "short" {
		t.Errorf("short text = %q", got)
	}
}

func TestOneLineCollapsesLineBreaks(t *testing.T) {
	if got := oneLine("a title\nwith\ttabs\r\nand breaks"); got != "a title with tabs and breaks" {
		t.Errorf("oneLine = %q", got)
	}
	if got := oneLine("plain  spacing kept"); got != "plain  spacing kept" {
		t.Errorf("oneLine changed text without line breaks: %q", got)
	}
}
