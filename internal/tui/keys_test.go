package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"opencode-dashboard/internal/source"
)

func TestTabsFollowTheWebNavigationOrder(t *testing.T) {
	want := []struct {
		id    tabID
		label string
	}{
		{tabOverview, "Overview"}, {tabDaily, "Daily"}, {tabProjects, "Projects"}, {tabTools, "Tools"},
		{tabModels, "Models"}, {tabSessions, "Sessions"}, {tabQuotas, "Quotas"},
	}
	if len(allTabs) != len(want) {
		t.Fatalf("tabs = %d, want %d", len(allTabs), len(want))
	}
	for i, w := range want {
		tab := allTabs[i]
		if tab.ID != w.id || tab.Label != w.label || tab.Index != i+1 {
			t.Errorf("tab %d = {%d %q index %d}, want {%d %q index %d}", i, tab.ID, tab.Label, tab.Index, w.id, w.label, i+1)
		}
		// The constants index allTabs; next/previous rely on it.
		if int(tab.ID) != i {
			t.Errorf("tab %q has id %d but sits at position %d", tab.Label, tab.ID, i)
		}
	}
	for _, tab := range allTabs {
		if strings.Contains(strings.ToLower(tab.Label), "config") {
			t.Errorf("the config explorer is a web-only audit view, found tab %q", tab.Label)
		}
	}
}

func TestNumberKeysJumpToTabs(t *testing.T) {
	m := newTestModel(120, 40)
	for i, tab := range allTabs {
		press(t, m, string(rune('1'+i)))
		if m.activeTab != tab.ID {
			t.Errorf("key %d selected tab %d, want %q", i+1, m.activeTab, tab.Label)
		}
	}
	for _, k := range []string{"0", "8", "9"} {
		press(t, m, "3", k)
		if m.activeTab != tabProjects {
			t.Errorf("key %q changed the tab to %d", k, m.activeTab)
		}
	}
}

func TestTabCyclingKeysWrapAround(t *testing.T) {
	for _, pair := range [][2]string{{"l", "h"}, {"right", "left"}, {"]", "["}} {
		m := newTestModel(120, 40)
		order := []tabID{tabDaily, tabProjects, tabTools, tabModels, tabSessions, tabQuotas, tabOverview}
		for _, want := range order {
			press(t, m, pair[0])
			if m.activeTab != want {
				t.Fatalf("%q moved to tab %d, want %d", pair[0], m.activeTab, want)
			}
		}
		press(t, m, pair[1])
		if m.activeTab != tabQuotas {
			t.Errorf("%q from Overview should wrap to Quotas, got tab %d", pair[1], m.activeTab)
		}
	}
}

func TestEnterOnARowOnlyPointsAtTheWebDashboard(t *testing.T) {
	for _, tab := range []tabID{tabDaily, tabProjects, tabTools, tabModels, tabSessions} {
		for _, k := range []string{"enter", "space"} {
			m, src := newRegistryModel(t, nil)
			drain(t, m, m.Init())
			m.activeTab = tab
			calls := src.dailyCalls.Load() + src.sessionsCalls.Load()

			_, cmd := m.Update(key(k))
			if cmd != nil {
				t.Errorf("tab %d: %s issued a command; a row has no drill-down in the TUI", tab, k)
			}
			if !strings.Contains(m.notice, "opencode-dashboard web") {
				t.Errorf("tab %d: %s notice = %q, want a pointer to the web dashboard", tab, k, m.notice)
			}
			if got := lastRow(m.render()); !strings.Contains(got, "opencode-dashboard web") {
				t.Errorf("tab %d: footer does not show the pointer: %q", tab, got)
			}
			if src.auditCalls.Load() != 0 || src.dailyCalls.Load()+src.sessionsCalls.Load() != calls {
				t.Errorf("tab %d: %s read data (audit calls %d)", tab, k, src.auditCalls.Load())
			}

			// The notice is one-shot: the next key clears it.
			press(t, m, "j")
			if m.notice != "" {
				t.Errorf("tab %d: notice survived the next key: %q", tab, m.notice)
			}
		}
	}
}

func TestSnapshotNeverLoadsAuditData(t *testing.T) {
	m, src := newRegistryModel(t, nil)
	drain(t, m, m.Init())
	press(t, m, "r", "2", "t", "d", "enter", "3", "enter", "6", "n", "s", "enter", "7")
	if !m.loaded {
		t.Fatal("snapshot did not load")
	}
	if got := src.auditCalls.Load(); got != 0 {
		t.Errorf("the TUI made %d audit calls (config, message, session/project detail, processing modes); it must make none", got)
	}
}

func TestRemovedAuditKeysAreInert(t *testing.T) {
	// "d" used to open the Codex requested-mode lens on Daily.
	m := newTestModel(120, 40)
	m.selectedSource = source.SourceCodex
	m.activeTab = tabDaily
	before := plain(m.render())
	_, cmd := m.Update(key("d"))
	if cmd != nil {
		t.Error("d issued a command")
	}
	if after := plain(m.render()); after != before {
		t.Errorf("d changed the Daily tab:\n%s", after)
	}
}

func TestQuitKeys(t *testing.T) {
	isQuit := func(cmd tea.Cmd) bool {
		if cmd == nil {
			return false
		}
		_, ok := cmd().(tea.QuitMsg)
		return ok
	}

	m := newTestModel(120, 40)
	if _, cmd := m.Update(key("q")); !isQuit(cmd) {
		t.Error("q should quit")
	}
	if _, cmd := m.Update(key("ctrl+c")); !isQuit(cmd) {
		t.Error("ctrl+c should quit")
	}

	// While a filter is being typed, q is text; ctrl+c still quits.
	m.activeTab = tabModels
	press(t, m, "/")
	if _, cmd := m.Update(key("q")); isQuit(cmd) {
		t.Fatal("q quit the app while typing a filter")
	}
	if m.models.filterDraft != "q" {
		t.Errorf("filter draft = %q, want q", m.models.filterDraft)
	}
	if _, cmd := m.Update(key("ctrl+c")); !isQuit(cmd) {
		t.Error("ctrl+c should quit even while typing")
	}

	// Help and pickers are not text entry: q quits from them.
	m = newTestModel(120, 40)
	press(t, m, "?")
	if _, cmd := m.Update(key("q")); !isQuit(cmd) {
		t.Error("q should quit from the help overlay")
	}
}

func TestFilterKeysOnStaticTables(t *testing.T) {
	m := newTestModel(120, 40)
	m.activeTab = tabProjects
	press(t, m, "/", "0", "7")
	if !m.filterMode || m.projects.filterDraft != "07" {
		t.Fatalf("filter draft = %q (mode %v), want 07", m.projects.filterDraft, m.filterMode)
	}
	// Keys that are shortcuts elsewhere are just text here.
	press(t, m, "S", "T", "r", "a", "backspace", "backspace", "backspace", "backspace")
	if m.sourcePicker.visible || m.periodPicker.visible || !m.autoRefresh || m.projects.filterDraft != "07" {
		t.Fatalf("shortcut keys leaked out of the filter prompt: draft %q", m.projects.filterDraft)
	}
	press(t, m, "enter")
	if m.filterMode || m.projects.filter != "07" {
		t.Fatalf("filter = %q (mode %v), want 07 applied", m.projects.filter, m.filterMode)
	}
	if got := len(m.visibleProjectEntries()); got != 1 {
		t.Errorf("filtered projects = %d, want 1", got)
	}
	assertContains(t, plain(m.render()), "1 of 40 projects", "filter: 07")

	// Esc abandons a draft and keeps the applied filter.
	press(t, m, "/", "x", "esc")
	if m.filterMode || m.projects.filter != "07" || m.projects.filterDraft != "" {
		t.Errorf("esc left filter %q draft %q", m.projects.filter, m.projects.filterDraft)
	}
}

func TestSortKeyCyclesEachTable(t *testing.T) {
	m := newTestModel(120, 40)

	m.activeTab = tabProjects
	m.projects.cursor = 5
	press(t, m, "s")
	if m.projects.sort != projectSortMessages || m.projects.cursor != 0 {
		t.Errorf("projects sort = %q cursor %d", m.projects.sort, m.projects.cursor)
	}
	m.activeTab = tabTools
	press(t, m, "s")
	if m.tools.sort != toolSortErrors {
		t.Errorf("tools sort = %q", m.tools.sort)
	}
	m.activeTab = tabModels
	press(t, m, "s")
	if m.models.sort != modelSortMessages {
		t.Errorf("models sort = %q", m.models.sort)
	}
	assertContains(t, lastRow(m.render()), "s sort:messages")
}

func TestCursorKeysMoveAndClamp(t *testing.T) {
	m := newTestModel(120, 40)
	m.activeTab = tabTools
	press(t, m, "j", "j", "down")
	if m.tools.cursor != 3 {
		t.Errorf("cursor after three downs = %d", m.tools.cursor)
	}
	press(t, m, "k", "up")
	if m.tools.cursor != 1 {
		t.Errorf("cursor after two ups = %d", m.tools.cursor)
	}
	press(t, m, "G")
	if m.tools.cursor != 39 {
		t.Errorf("G cursor = %d, want 39", m.tools.cursor)
	}
	press(t, m, "j")
	if m.tools.cursor != 39 {
		t.Errorf("cursor ran past the last row: %d", m.tools.cursor)
	}
	press(t, m, "g", "k")
	if m.tools.cursor != 0 {
		t.Errorf("cursor ran above the first row: %d", m.tools.cursor)
	}
}

func TestDailyCursorFollowsTheLatestDayUntilMoved(t *testing.T) {
	m := newTestModel(120, 40)
	m.activeTab = tabDaily
	if m.dailyCursor >= 0 {
		t.Fatalf("daily cursor starts at %d, want it following the latest day", m.dailyCursor)
	}
	assertContains(t, plain(m.render()), "> 06-30")

	press(t, m, "k")
	if m.dailyCursor != 28 {
		t.Errorf("k from the latest day = %d, want 28", m.dailyCursor)
	}
	press(t, m, "g")
	if m.dailyCursor != 0 {
		t.Errorf("g = %d, want 0", m.dailyCursor)
	}
	assertContains(t, plain(m.render()), "> 06-01")
	press(t, m, "G")
	if m.dailyCursor >= 0 {
		t.Errorf("G = %d, want it following the latest day again", m.dailyCursor)
	}

	press(t, m, "t")
	if m.dailyMetric != dailyMetricSessions {
		t.Errorf("t metric = %q, want sessions", m.dailyMetric)
	}
	assertContains(t, lastRow(m.render()), "t metric:sessions")
}

func TestSessionsPagingSortAndFilterReloadThePage(t *testing.T) {
	m, src := newRegistryModel(t, nil)
	drain(t, m, m.Init())
	m.activeTab = tabSessions
	query := func() string {
		q := src.lastSessionQuery.Load()
		return string(q.Sort) + "/" + q.Filter + "/" + strings.Repeat("p", q.Page)
	}
	calls, dailyCalls := src.sessionsCalls.Load(), src.dailyCalls.Load()

	press(t, m, "n")
	if src.sessionsCalls.Load() != calls+1 || m.sessions.page != 2 || query() != "newest//pp" {
		t.Fatalf("n: calls %d page %d query %s", src.sessionsCalls.Load()-calls, m.sessions.page, query())
	}
	press(t, m, "p")
	if m.sessions.page != 1 {
		t.Errorf("p: page %d, want 1", m.sessions.page)
	}
	press(t, m, "p") // already on the first page: nothing to load
	if got := src.sessionsCalls.Load(); got != calls+2 {
		t.Errorf("p on page 1 reloaded (calls %d)", got-calls)
	}

	press(t, m, "n", "s")
	if m.sessions.sort != "oldest" || m.sessions.page != 1 || query() != "oldest//p" {
		t.Errorf("s: sort %q page %d query %s", m.sessions.sort, m.sessions.page, query())
	}
	press(t, m, "/", "a", "p", "i", "enter")
	if m.sessions.filter != "api" || query() != "oldest/api/p" {
		t.Errorf("filter: %q query %s", m.sessions.filter, query())
	}
	if m.sessionsLoading || m.loading {
		t.Error("loading flags stuck after the page loaded")
	}
	// Only the sessions page reloads; the rest of the snapshot is untouched.
	if got := src.dailyCalls.Load(); got != dailyCalls {
		t.Errorf("paging reloaded the whole snapshot (%d extra daily calls)", got-dailyCalls)
	}
}

func TestHelpListsTheCurrentKeys(t *testing.T) {
	m := newTestModel(100, 30)
	press(t, m, "?")
	if !m.helpVisible {
		t.Fatal("? did not open help")
	}
	help := plain(m.render())
	assertContains(t, help,
		"Keyboard help", "1-7", "switch data source", "time range", "refresh now",
		"auto-refresh every 60s on/off", "filter the table", "cycle the table sort",
		"next / previous page (Sessions)", "cycle the metric (Daily)", "quit",
		"drill-downs are in the web UI", "opencode-dashboard web",
	)
	assertNotContains(t, help, "Config", "overlay", "Enter     open", "requested-mode", "Day Messages")
	assertContains(t, lastRow(help), "HELP")

	// Keys other than ?/Esc do nothing while help is open.
	press(t, m, "3", "j")
	if !m.helpVisible || m.activeTab != tabOverview {
		t.Error("a key leaked through the help overlay")
	}
	press(t, m, "esc")
	if m.helpVisible {
		t.Error("esc did not close help")
	}
	press(t, m, "?", "?")
	if m.helpVisible {
		t.Error("? did not toggle help closed")
	}
}

func TestHelpKeepsTheWebPointerOnSmallTerminals(t *testing.T) {
	for _, size := range frameSizes {
		m := newTestModel(size.width, size.height)
		m.helpVisible = true
		help := plain(assertFrameFits(t, m, "help"))
		assertContains(t, help, "drill-downs are in the web UI", "opencode-dashboard web")
		// No help row is cut off by the box at any supported width.
		for _, line := range strings.Split(help, "\n") {
			if strings.Contains(line, "…") {
				t.Errorf("%dx%d: help row truncated: %q", size.width, size.height, line)
			}
		}
	}
	// With room for it, the whole key list is shown.
	m := newTestModel(80, 24)
	m.helpVisible = true
	assertContains(t, plain(m.render()), "jump to tab · previous/next tab", "q  Ctrl+C", "quit")
}

func TestFooterHintsPerTab(t *testing.T) {
	wide := map[tabID][]string{
		tabOverview: {"T range", "r refresh", "a auto", "1-7 tabs", "? help", "q quit"},
		tabDaily:    {"j/k day", "t metric:cost", "S source", "T range", "details: web UI"},
		tabProjects: {"j/k move", "/ filter", "s sort:cost", "S source", "details: web UI"},
		tabTools:    {"j/k move", "/ filter", "s sort:runs"},
		tabModels:   {"j/k move", "/ filter", "s sort:cost"},
		tabSessions: {"j/k move", "n/p page", "/ filter", "s sort:newest", "details: web UI"},
		tabQuotas:   {"j/k scroll", "r refresh", "a auto"},
	}
	for tab, wants := range wide {
		m := newTestModel(160, 40)
		m.activeTab = tab
		footer := lastRow(m.render())
		assertContains(t, footer, wants...)
		assertNotContains(t, footer, "Enter detail", "Enter day", "d lens", "sections")
	}

	// The Quotas tab ignores the time range and the selected source.
	m := newTestModel(160, 40)
	m.activeTab = tabQuotas
	assertNotContains(t, lastRow(m.render()), "T range", "S source")

	// A narrow footer keeps this tab's keys and help/quit, and never ends in
	// a cut-off hint.
	for _, tab := range allTabs {
		m := newTestModel(minWidth, 24)
		m.activeTab = tab.ID
		footer := strings.TrimSpace(lastRow(m.render()))
		assertContains(t, footer, "? help", "q quit")
		if strings.Contains(footer, "…") {
			t.Errorf("tab %s: narrow footer truncated a hint: %q", tab.Label, footer)
		}
	}
	m = newTestModel(80, 24)
	m.activeTab = tabSessions
	assertContains(t, lastRow(m.render()), "j/k move", "n/p page", "/ filter", "s sort:newest")
	m = newTestModel(minWidth, 24)
	m.activeTab = tabSessions
	assertContains(t, lastRow(m.render()), "j/k move", "n/p page", "/ filter")
}

func TestFooterDescribesWhateverOwnsTheKeyboard(t *testing.T) {
	m := newTestModel(120, 40)
	m.activeTab = tabModels
	press(t, m, "/")
	assertContains(t, lastRow(m.render()), "FILTER", "Enter apply", "Esc cancel")
	press(t, m, "esc", "T")
	assertContains(t, lastRow(m.render()), "TIME RANGE", "Enter apply")
	press(t, m, "G", "enter")
	assertContains(t, lastRow(m.render()), "CUSTOM RANGE", "YYYY-MM-DD", "Tab switch field")
	press(t, m, "esc", "esc", "S")
	assertContains(t, lastRow(m.render()), "DATA SOURCE", "Enter select")
}
