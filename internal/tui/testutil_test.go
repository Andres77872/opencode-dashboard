package tui

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"opencode-dashboard/internal/quota"
	"opencode-dashboard/internal/source"
	"opencode-dashboard/internal/stats"
)

// testNow is the fixed clock every rendering test uses.
var testNow = time.Date(2026, 7, 20, 12, 0, 0, 0, time.UTC)

func joined(lines []string) string { return strings.Join(lines, "\n") }

// fakeSource is a canned source.Source: the only way the TUI reads usage.
type fakeSource struct {
	id   source.SourceID
	data dashboardData

	dailyCalls    atomic.Int64
	sessionsCalls atomic.Int64
	// Calls the lean TUI must never make.
	auditCalls atomic.Int64

	lastSessionQuery atomic.Pointer[stats.SessionQuery]
}

func (f *fakeSource) Info(context.Context) source.SourceInfo {
	return source.SourceInfo{ID: f.id, Label: "Fake " + string(f.id), Available: true, Enabled: true, Path: "/tmp/fake/" + string(f.id)}
}

func (f *fakeSource) Overview(context.Context, stats.PeriodQuery) (stats.OverviewStats, error) {
	return stats.OverviewStats{Sessions: 3, Messages: 40, Requests: 38, Days: 7}, nil
}

func (f *fakeSource) Daily(context.Context, stats.PeriodQuery, ...stats.Granularity) (stats.DailyStats, error) {
	f.dailyCalls.Add(1)
	return f.data.Daily, nil
}

func (f *fakeSource) DailyDimension(context.Context, string, stats.PeriodQuery, ...stats.Granularity) (stats.DailyDimensionStats, error) {
	f.auditCalls.Add(1)
	return stats.DailyDimensionStats{}, nil
}

func (f *fakeSource) Models(context.Context, stats.PeriodQuery) (stats.ModelStats, error) {
	return f.data.Models, nil
}

func (f *fakeSource) Tools(context.Context, stats.PeriodQuery) (stats.ToolStats, error) {
	return f.data.Tools, nil
}

func (f *fakeSource) Projects(context.Context, stats.PeriodQuery) (stats.ProjectStats, error) {
	return f.data.Projects, nil
}

func (f *fakeSource) ProjectByID(context.Context, string, stats.PeriodQuery, int, int) (*stats.ProjectDetail, error) {
	f.auditCalls.Add(1)
	return nil, nil
}

func (f *fakeSource) Sessions(_ context.Context, query stats.SessionQuery) (stats.SessionList, error) {
	f.sessionsCalls.Add(1)
	f.lastSessionQuery.Store(&query)
	list := f.data.Sessions
	list.Page, list.PageSize = max(query.Page, 1), query.PageSize
	return list, nil
}

func (f *fakeSource) SessionByID(context.Context, string) (*stats.SessionDetail, error) {
	f.auditCalls.Add(1)
	return nil, nil
}

func (f *fakeSource) Messages(context.Context, stats.PeriodQuery, int, int, stats.MessageSort) (stats.MessageList, error) {
	f.auditCalls.Add(1)
	return stats.MessageList{}, nil
}

func (f *fakeSource) MessageByID(context.Context, string) (*stats.MessageDetail, error) {
	f.auditCalls.Add(1)
	return nil, nil
}

func (f *fakeSource) Config(context.Context) (stats.ConfigView, error) {
	f.auditCalls.Add(1)
	return stats.ConfigView{}, nil
}

// fakeQuotas is a canned QuotaProvider that counts how often it is asked.
type fakeQuotas struct {
	resp  quota.Response
	calls atomic.Int64
}

func (f *fakeQuotas) Quotas(context.Context) quota.Response {
	f.calls.Add(1)
	return f.resp
}

// sampleData is a busy dashboard: enough rows in every table to overflow any
// terminal in the size matrix, plus long and awkward names.
func sampleData() dashboardData {
	estimated := stats.CostEstimatedAPIEquivalent
	var data dashboardData

	for day := 1; day <= 30; day++ {
		data.Daily.Days = append(data.Daily.Days, stats.DayStats{
			Date:       fmt.Sprintf("2026-06-%02d", day),
			Sessions:   int64(day % 7),
			Messages:   int64(day * 37),
			Requests:   int64(day * 31),
			Cost:       float64(day) * 12.34,
			Tokens:     stats.TokenStats{Input: int64(day) * 120_000, Output: int64(day) * 30_000},
			CostStatus: estimated,
		})
	}
	data.Daily.CostStatus = estimated

	for i := 0; i < 40; i++ {
		data.Models.Models = append(data.Models.Models, stats.ModelEntry{
			ModelID:    fmt.Sprintf("provider/some-quite-long-model-identifier-with-a-date-suffix-%02d", i),
			ProviderID: "a-long-provider-name",
			Sessions:   int64(40 - i),
			Messages:   int64((40 - i) * 1234),
			Cost:       float64(40-i) * 3.21,
			Tokens:     stats.TokenStats{Input: int64(40-i) * 1_000_000, Output: 250_000, Reasoning: 9_000},
			CostStatus: estimated,
		})
		data.Tools.Tools = append(data.Tools.Tools, stats.ToolEntry{
			Name:        fmt.Sprintf("mcp__a_server_with_a_long_name__and_a_long_tool_name_%02d", i),
			Invocations: int64((40 - i) * 100),
			Successes:   int64((40 - i) * 90),
			Failures:    int64((40 - i) * 10),
			Sessions:    int64(40 - i),
		})
		data.Projects.Projects = append(data.Projects.Projects, stats.ProjectEntry{
			ProjectID:   fmt.Sprintf("project-%02d", i),
			ProjectName: fmt.Sprintf("a-project-with-a-rather-long-directory-name-%02d", i),
			Sessions:    int64(40 - i),
			Messages:    int64((40 - i) * 321),
			Cost:        float64(40-i) * 7.5,
			Tokens:      stats.TokenStats{Input: int64(40-i) * 500_000},
		})
	}

	for i := 0; i < 50; i++ {
		data.Sessions.Sessions = append(data.Sessions.Sessions, stats.SessionEntry{
			ID:           fmt.Sprintf("session-%02d", i),
			Title:        fmt.Sprintf("A session title that is long enough to need truncating in any terminal\nwith a second line %02d", i),
			ProjectName:  "a-project-with-a-rather-long-directory-name",
			TimeCreated:  testNow.Add(-time.Duration(i) * time.Hour),
			TimeUpdated:  testNow.Add(-time.Duration(i) * time.Minute),
			MessageCount: int64(i * 111),
			Cost:         float64(i) * 1.11,
			CostStatus:   estimated,
		})
	}
	data.Sessions.Total = 500
	data.Sessions.Page = 1
	data.Sessions.PageSize = 50

	data.AllOverview = sampleAggregate()
	return data
}

func sampleAggregate() source.AllSourcesOverview {
	estimated := stats.CostEstimatedAPIEquivalent
	ao := source.AllSourcesOverview{
		Total: stats.OverviewStats{
			Sessions: 1234, Messages: 567_890, Requests: 512_345, Days: 30,
			Tokens: stats.TokenStats{Input: 2_500_000_000, Output: 120_000_000, Reasoning: 9_000_000, Cache: stats.CacheStats{Read: 9_000_000_000, Write: 400_000_000}},
		},
		MessagesPerSession: 460.2,
		TokensPerMessage:   stats.AvgTokenStats{Input: 4402, Output: 211, Reasoning: 15},
		Errors:             []source.SourceLoadError{{SourceID: "qwen_code"}},
	}
	ao.TokenDistribution = ao.Total.Tokens
	for i, id := range source.KnownIDs() {
		ao.Sources = append(ao.Sources, source.SourceOverview{
			SourceID:   string(id),
			Label:      "Source " + string(id),
			TokenShare: float64(i+1) / 21,
			Overview: stats.OverviewStats{
				Sessions: int64(i * 50), Messages: int64(i * 90_000), Requests: int64(i * 80_000),
				Cost: float64(i) * 1234.56, CostStatus: estimated,
				Tokens: stats.TokenStats{Input: int64(i) * 400_000_000},
			},
			Trend: []stats.DayStats{
				{Date: "2026-07-18", Requests: int64(i * 10)},
				{Date: "2026-07-19", Requests: int64(i * 30)},
				{Date: "2026-07-20", Requests: int64(i * 20)},
			},
		})
	}
	for i := 0; i < 5; i++ {
		ao.TopModels = append(ao.TopModels, stats.ModelEntry{SourceID: "claude_code", ModelID: fmt.Sprintf("a-long-model-identifier-%d", i), Cost: 99.5, CostStatus: estimated})
		ao.TopProjects = append(ao.TopProjects, stats.ProjectEntry{SourceID: "codex", ProjectName: fmt.Sprintf("a-long-project-directory-name-%d", i), Cost: 12.25})
		ao.TopTools = append(ao.TopTools, stats.ToolEntry{SourceID: "antigravity", Name: fmt.Sprintf("a_long_tool_name_%d", i), Invocations: 14_000})
	}
	return ao
}

// sampleQuotas covers every provider state: live, stale, and not set up.
func sampleQuotas() quota.Response {
	return quota.Response{
		FetchedAtMS: testNow.UnixMilli(),
		Providers: []quota.ProviderQuota{
			{
				Provider: quota.ProviderCodex, Label: "Codex", Plan: "pro", Status: quota.StatusOK,
				AsOfMS: testNow.Add(-30 * time.Second).UnixMilli(),
				Windows: []quota.Window{
					{ID: "5h", UsedPercent: 42, ResetsAt: testNow.Add(130 * time.Minute).Unix(), WindowMinutes: 300},
					{ID: "weekly", UsedPercent: 95, ResetsAt: testNow.Add(100 * time.Hour).Unix(), WindowMinutes: 10080},
				},
			},
			{
				Provider: quota.ProviderClaude, Label: "Claude Code", Plan: "max", Status: quota.StatusStale,
				Reason: "snapshot is 3h old", AsOfMS: testNow.Add(-3 * time.Hour).UnixMilli(),
				Windows: []quota.Window{{ID: "5h", Label: "5h limit", UsedPercent: 71, ResetsAt: testNow.Add(-time.Minute).Unix()}},
			},
			{
				Provider: quota.ProviderKimi, Label: "Kimi Code", Status: quota.StatusOK,
				AsOfMS:  testNow.UnixMilli(),
				Windows: []quota.Window{{ID: "weekly", UsedPercent: 3, WindowMinutes: 10080}},
				ExtraUsage: &quota.ExtraUsage{
					BalanceCents: 1234, MonthlyUsedCents: 250, Currency: "USD",
					MonthlyChargeLimitEnabled: true, MonthlyChargeLimitCents: 5000,
				},
			},
			{
				Provider: quota.ProviderMiniMax, Label: "MiniMax", Status: quota.StatusUnavailable,
				Reason: "no MiniMax API key configured",
				Help:   `Set MINIMAX_API_KEY or add a MiniMax credential with "opencode auth login", then refresh quotas.`,
			},
		},
	}
}

// newTestModel is a fully loaded model at width x height. It has no registry:
// rendering must never need one.
func newTestModel(width, height int) *model {
	m := newModel(nil, source.SourceClaudeCode, Options{Version: "v1.2.3 (abc1234)", Quotas: &fakeQuotas{resp: sampleQuotas()}})
	m.now = func() time.Time { return testNow }
	m.width, m.height, m.sized = width, height, true
	m.srcInfo = source.SourceInfo{ID: source.SourceClaudeCode, Label: "Claude Code", Available: true, Enabled: true, Path: "/home/someone/.claude/projects"}
	m.data = sampleData()
	m.loaded, m.aggLoaded = true, true
	m.lastLoaded = testNow
	m.quotas = quotaState{resp: sampleQuotas(), loaded: true}
	return m
}

// newRegistryModel is a model wired to a real registry holding one fake
// source, for tests that exercise loading.
func newRegistryModel(t *testing.T, quotas QuotaProvider) (*model, *fakeSource) {
	t.Helper()
	src := &fakeSource{id: source.SourceClaudeCode, data: sampleData()}
	reg := source.NewRegistry(source.SourceClaudeCode)
	if err := reg.Register(src); err != nil {
		t.Fatalf("register fake source: %v", err)
	}
	reg.SetStartupID(source.SourceClaudeCode)
	m := newModel(reg, source.SourceClaudeCode, Options{Version: "test", Quotas: quotas})
	m.now = func() time.Time { return testNow }
	return m, src
}

// pendingTick is what a scheduled tick becomes under test: the delay it asked
// for and the message it would deliver, available immediately.
type pendingTick struct {
	after time.Duration
	msg   tea.Msg
}

func TestMain(m *testing.M) {
	tickAfter = func(d time.Duration, fn func(time.Time) tea.Msg) tea.Cmd {
		return func() tea.Msg { return pendingTick{after: d, msg: fn(testNow)} }
	}
	os.Exit(m.Run())
}

// drain runs a command and every command its messages lead to, feeding each
// message back through Update. Scheduled ticks are not delivered; they are
// returned so a test can assert on them and deliver the ones it wants.
func drain(t *testing.T, m *model, cmd tea.Cmd) []pendingTick {
	t.Helper()
	var ticks []pendingTick
	for depth := 0; cmd != nil; depth++ {
		if depth > 50 {
			t.Fatal("commands did not settle")
		}
		var next []tea.Cmd
		for _, msg := range flatten(cmd()) {
			if tick, ok := msg.(pendingTick); ok {
				ticks = append(ticks, tick)
				continue
			}
			if _, c := m.Update(msg); c != nil {
				next = append(next, c)
			}
		}
		cmd = nil
		if len(next) > 0 {
			cmd = tea.Batch(next...)
		}
	}
	return ticks
}

// flatten expands batch messages into the plain messages they carry.
func flatten(msg tea.Msg) []tea.Msg {
	switch v := msg.(type) {
	case nil:
		return nil
	case tea.BatchMsg:
		var out []tea.Msg
		for _, cmd := range v {
			if cmd != nil {
				out = append(out, flatten(cmd())...)
			}
		}
		return out
	default:
		return []tea.Msg{msg}
	}
}

// autoTicks keeps only the auto-refresh ticks.
func autoTicks(ticks []pendingTick) []pendingTick {
	var out []pendingTick
	for _, tick := range ticks {
		if _, ok := tick.msg.(autoRefreshTickMsg); ok {
			out = append(out, tick)
		}
	}
	return out
}

func windowSize(width, height int) tea.WindowSizeMsg {
	return tea.WindowSizeMsg{Width: width, Height: height}
}

func key(text string) tea.KeyPressMsg {
	switch text {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "backspace":
		return tea.KeyPressMsg{Code: tea.KeyBackspace}
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	case "space":
		return tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	case "ctrl+c":
		return tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	case "left":
		return tea.KeyPressMsg{Code: tea.KeyLeft}
	case "right":
		return tea.KeyPressMsg{Code: tea.KeyRight}
	}
	r := []rune(text)[0]
	return tea.KeyPressMsg{Code: r, Text: text}
}

// press sends keys through Update, draining every command they produce, and
// returns the ticks those commands scheduled.
func press(t *testing.T, m *model, keys ...string) []pendingTick {
	t.Helper()
	var ticks []pendingTick
	for _, k := range keys {
		_, cmd := m.Update(key(k))
		ticks = append(ticks, drain(t, m, cmd)...)
	}
	return ticks
}

var ansiSGR = regexp.MustCompile(`\x1b\[[0-9;:]*m`)

// plain strips styling so tests can assert on what the user reads.
func plain(s string) string { return ansiSGR.ReplaceAllString(s, "") }

func plainLines(lines []string) string { return plain(joined(lines)) }

// assertContains fails unless every want appears in the plain text.
func assertContains(t *testing.T, text string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
}

func assertNotContains(t *testing.T, text string, rejects ...string) {
	t.Helper()
	for _, reject := range rejects {
		if strings.Contains(text, reject) {
			t.Errorf("unexpected %q in:\n%s", reject, text)
		}
	}
}
