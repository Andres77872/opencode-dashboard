package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	usagecache "opencode-dashboard/internal/cache"
	"opencode-dashboard/internal/pricingalias"
	"opencode-dashboard/internal/source"
	"opencode-dashboard/internal/source/codex"
	"opencode-dashboard/internal/stats"
	"opencode-dashboard/internal/web"
)

func newTestCache(t *testing.T) *usagecache.Store {
	t.Helper()
	store, err := usagecache.Open(context.Background(), filepath.Join(t.TempDir(), "usage-cache.sqlite"))
	if err != nil {
		t.Fatalf("open test cache: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func newTestCacheRuntime(t *testing.T) *cacheRuntime {
	t.Helper()
	store := newTestCache(t)
	return &cacheRuntime{
		store:  store,
		path:   store.Path(),
		source: "test cache",
		live:   make(map[source.SourceID]source.Source),
		cached: make(map[source.SourceID]bool),
	}
}

// The first two OpenCode batches observed in the web startup flow on
// 2026-12-31. A poll must see progress before the source is committed,
// without every batch pushing earlier phases out of Activity.
func TestCacheActivityShowsLiveProgressByPhase(t *testing.T) {
	c := &cacheRuntime{}
	c.job = cacheJobState{Running: true, Status: "running", CurrentSourceID: source.SourceOpenCode}
	c.updateJobProgress("OpenCode", usagecache.SyncProgress{
		SourceID: "opencode", Phase: "batches", Done: 1, Total: 11, Messages: 8192, Tools: 13311,
	})
	first := c.jobSnapshot()
	c.updateJobProgress("OpenCode", usagecache.SyncProgress{
		SourceID: "opencode", Phase: "batches", Done: 2, Total: 11, Messages: 16384, Tools: 27276,
	})
	second := c.jobSnapshot()
	if len(first.Logs) != 1 || !strings.Contains(first.Logs[0].Message, "8,192 messages") ||
		len(second.Logs) != 1 || !strings.Contains(second.Logs[0].Message, "27,276 tool calls") {
		t.Fatalf("expected a single evolving entry, got %v then %v", first.Logs, second.Logs)
	}
	c.updateJobProgress("OpenCode", usagecache.SyncProgress{
		SourceID: "opencode", Phase: "write", Done: 8192, Total: 84029, Requests: 7643,
	})
	writing := c.jobSnapshot()
	if len(writing.Logs) != 2 || writing.Logs[0] != second.Logs[0] || writing.Logs[1].SourceID != "opencode" ||
		!strings.Contains(writing.Logs[1].Message, "7,643 model requests") {
		t.Fatalf("expected both reading and indexing in Activity, got %v", writing.Logs)
	}
}

// TestAutoSyncTickWrapsRawSource: a source left raw (startup sync never ran)
// becomes cache-backed after one periodic tick, and a second tick keeps the
// existing cached wrapper instead of churning it.
func TestAutoSyncTickWrapsRawSource(t *testing.T) {
	cache := newTestCacheRuntime(t)
	registry := source.NewRegistry(source.SourceOpenCode)
	cache.registry = registry

	codexSrc := codex.New(codex.Options{CodexHome: codexFixtureHome(), PathSource: "test fixture"})
	cache.rememberSource(codexSrc)
	if err := registry.Register(codexSrc); err != nil {
		t.Fatalf("register codex source: %v", err)
	}
	cache.queueInitialSync(sourceIDOf(codexSrc))

	cache.runAutoSyncTick()

	if !cache.isCached(source.SourceCodex) {
		t.Fatalf("source not cached after auto-sync tick")
	}
	cache.mu.Lock()
	pending := len(cache.pendingInitial)
	target := cache.job.Target
	running := cache.job.Running
	cache.mu.Unlock()
	if pending != 0 {
		t.Fatalf("auto-sync tick left %d pending initial syncs", pending)
	}
	if target != "auto" || running {
		t.Fatalf("job state after tick = target %q running %v, want finished auto job", target, running)
	}
	wrapped, err := registry.Resolve(string(source.SourceCodex))
	if err != nil {
		t.Fatalf("Resolve() failed: %v", err)
	}
	if _, ok := wrapped.(*usagecache.CachedSource); !ok {
		t.Fatalf("registry entry is %T, want *usagecache.CachedSource", wrapped)
	}

	// A second tick must not replace the cached wrapper.
	cache.runAutoSyncTick()
	again, err := registry.Resolve(string(source.SourceCodex))
	if err != nil {
		t.Fatalf("Resolve() after second tick failed: %v", err)
	}
	if again != wrapped {
		t.Fatalf("second tick re-wrapped the cached source (wrapper churn)")
	}
}

// TestRebuildSweepsUnknownSources: "rebuild the entire database" also removes
// cached rows for sources that are no longer registered with the runtime.
func TestRebuildSweepsUnknownSources(t *testing.T) {
	ctx := context.Background()
	cache := newTestCacheRuntime(t)
	registry := source.NewRegistry(source.SourceOpenCode)
	cache.registry = registry

	// Seed rows for a source the runtime does not know about (renamed or
	// de-configured since it was cached).
	ghost := codex.New(codex.Options{CodexHome: codexFixtureHome(), PathSource: "test fixture"})
	if _, err := cache.store.SyncSourceWithOptions(ctx, ghost, usagecache.SyncOptions{}); err != nil {
		t.Fatalf("seed ghost source: %v", err)
	}
	if _, ok, err := cache.store.SourceStatus(ctx, string(source.SourceCodex)); err != nil || !ok {
		t.Fatalf("ghost state not seeded: ok=%v err=%v", ok, err)
	}

	status, err := cache.Sync(ctx, "", "rebuild")
	if err != nil {
		t.Fatalf("Sync(rebuild) failed to start: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		status, err = cache.Status(ctx)
		if err != nil {
			t.Fatalf("Status() failed: %v", err)
		}
		if status.Sync != nil && !status.Sync.Running {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if status.Sync == nil || status.Sync.Running {
		t.Fatalf("rebuild job never finished: %#v", status.Sync)
	}

	if _, ok, err := cache.store.SourceStatus(ctx, string(source.SourceCodex)); err != nil {
		t.Fatalf("SourceStatus() failed: %v", err)
	} else if ok {
		t.Fatalf("rebuild kept state for an unregistered source")
	}
	var mentioned bool
	for _, entry := range status.Sync.Logs {
		if strings.Contains(entry.Message, "no longer configured") {
			mentioned = true
			break
		}
	}
	if !mentioned {
		t.Fatalf("job log never mentioned the swept sources: %#v", status.Sync.Logs)
	}
}

// TestAutoSyncTickSkipsWhileJobRunning: a manual/startup job wins.
func TestAutoSyncTickSkipsWhileJobRunning(t *testing.T) {
	cache := newTestCacheRuntime(t)
	codexSrc := codex.New(codex.Options{CodexHome: codexFixtureHome(), PathSource: "test fixture"})
	cache.rememberSource(codexSrc)

	cache.mu.Lock()
	cache.job.Running = true
	cache.job.Target = "manual"
	cache.mu.Unlock()

	cache.runAutoSyncTick()

	cache.mu.Lock()
	target := cache.job.Target
	cache.mu.Unlock()
	if target != "manual" {
		t.Fatalf("tick replaced a running job: target = %q", target)
	}
	if cache.isCached(source.SourceCodex) {
		t.Fatalf("tick synced despite a running job")
	}
}

// TestCacheRuntimeCloseReapsAutoSyncLoop: Close cancels the loop and waits it
// out instead of leaking the goroutine.
func TestCacheRuntimeCloseReapsAutoSyncLoop(t *testing.T) {
	cache := newTestCacheRuntime(t)
	cache.lifeCtx, cache.lifeCancel = context.WithCancel(context.Background())
	cache.startAutoSync()

	done := make(chan error, 1)
	go func() { done <- cache.Close() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Close() failed: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("Close() never returned; auto-sync loop not reaped")
	}
}

func TestSyncJobContinuesPastFailingSource(t *testing.T) {
	ctx := context.Background()
	cache := newTestCacheRuntime(t)
	registry := source.NewRegistry(source.SourceOpenCode)
	cache.registry = registry

	failing := &failingTestSource{}
	codexSrc := codex.New(codex.Options{CodexHome: codexFixtureHome(), PathSource: "test fixture"})
	cache.rememberSource(failing)
	cache.rememberSource(codexSrc)
	if err := registry.Register(failing); err != nil {
		t.Fatalf("register failing source: %v", err)
	}
	if err := registry.Register(codexSrc); err != nil {
		t.Fatalf("register codex source: %v", err)
	}

	status, err := cache.Sync(ctx, "all", "")
	if err != nil {
		t.Fatalf("Sync(all) failed to start: %v", err)
	}
	if status.Sync == nil || !status.Sync.Running {
		t.Fatalf("sync job did not start: %#v", status)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		status, err = cache.Status(ctx)
		if err != nil {
			t.Fatalf("Status() failed: %v", err)
		}
		if status.Sync != nil && !status.Sync.Running {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if status.Sync == nil || status.Sync.Running {
		t.Fatalf("sync job never finished: %#v", status.Sync)
	}
	if status.Sync.Status != "error" || !strings.Contains(status.Sync.Error, "Failing Test") {
		t.Fatalf("job status = %q error = %q, want error naming the failing source", status.Sync.Status, status.Sync.Error)
	}
	if status.Sync.Completed != 2 {
		t.Fatalf("job completed = %d, want 2 (failing source must not abort the rest)", status.Sync.Completed)
	}
	if !cache.isCached(source.SourceCodex) {
		t.Fatalf("codex was not cached after job; one failing source aborted the rest")
	}
}

func TestSyncRebuildAlwaysTargetsAllSources(t *testing.T) {
	ctx := context.Background()
	cache := newTestCacheRuntime(t)
	registry := source.NewRegistry(source.SourceOpenCode)
	cache.registry = registry

	failing := &failingTestSource{}
	codexSrc := codex.New(codex.Options{CodexHome: codexFixtureHome(), PathSource: "test fixture"})
	cache.rememberSource(failing)
	cache.rememberSource(codexSrc)
	if err := registry.Register(failing); err != nil {
		t.Fatalf("register failing source: %v", err)
	}
	if err := registry.Register(codexSrc); err != nil {
		t.Fatalf("register codex source: %v", err)
	}

	status, err := cache.Sync(ctx, string(source.SourceCodex), "rebuild")
	if err != nil {
		t.Fatalf("Sync(codex, rebuild) failed to start: %v", err)
	}
	if status.Sync == nil {
		t.Fatalf("sync job did not start: %#v", status)
	}
	if status.Sync.Target != "all" {
		t.Fatalf("rebuild target = %q, want %q (rebuild must cover the whole database)", status.Sync.Target, "all")
	}
	if status.Sync.Total != 2 {
		t.Fatalf("rebuild total = %d, want 2 (every registered source)", status.Sync.Total)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		status, err = cache.Status(ctx)
		if err != nil {
			t.Fatalf("Status() failed: %v", err)
		}
		if status.Sync != nil && !status.Sync.Running {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if status.Sync == nil || status.Sync.Running {
		t.Fatalf("sync job never finished: %#v", status.Sync)
	}
}

func TestNotifyPricingChangeStartsAndQueuesTargetedSync(t *testing.T) {
	ctx := context.Background()

	t.Run("disabled and unknown source states", func(t *testing.T) {
		disabled := &cacheRuntime{disabled: true}
		if got := disabled.NotifyPricingChange(ctx, source.SourceCodex); got != web.PricingChangeStatusDisabled {
			t.Fatalf("disabled status = %q, want %q", got, web.PricingChangeStatusDisabled)
		}
		cache := newTestCacheRuntime(t)
		if got := cache.NotifyPricingChange(ctx, source.SourceCodex); got != web.PricingChangeStatusUnavailable {
			t.Fatalf("unknown source status = %q, want %q", got, web.PricingChangeStatusUnavailable)
		}
	})

	t.Run("starts immediately", func(t *testing.T) {
		cache := newTestCacheRuntime(t)
		codexSrc := codex.New(codex.Options{CodexHome: codexFixtureHome(), PathSource: "test fixture"})
		cache.rememberSource(codexSrc)
		if got := cache.NotifyPricingChange(ctx, source.SourceCodex); got != web.PricingChangeStatusStarted {
			t.Fatalf("status = %q, want %q", got, web.PricingChangeStatusStarted)
		}
		waitForCacheJob(t, cache)
		cache.mu.Lock()
		target := cache.job.Target
		cache.mu.Unlock()
		if target != string(source.SourceCodex) {
			t.Fatalf("target = %q, want %q", target, source.SourceCodex)
		}
	})

	t.Run("queues behind running job", func(t *testing.T) {
		cache := newTestCacheRuntime(t)
		codexSrc := codex.New(codex.Options{CodexHome: codexFixtureHome(), PathSource: "test fixture"})
		cache.rememberSource(codexSrc)
		cache.mu.Lock()
		cache.job = cacheJobState{Running: true, Status: "running"}
		cache.mu.Unlock()

		if got := cache.NotifyPricingChange(ctx, source.SourceCodex); got != web.PricingChangeStatusQueued {
			t.Fatalf("status = %q, want %q", got, web.PricingChangeStatusQueued)
		}
		cache.finishJob(nil)
		cache.startPendingPricingSync()
		waitForCacheJob(t, cache)
		cache.mu.Lock()
		pending := len(cache.pendingPricing)
		target := cache.job.Target
		cache.mu.Unlock()
		if pending != 0 || target != string(source.SourceCodex) {
			t.Fatalf("queued sync state: pending=%d target=%q", pending, target)
		}
	})
}

func waitForCacheJob(t *testing.T, cache *cacheRuntime) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		cache.mu.Lock()
		running := cache.job.Running
		cache.mu.Unlock()
		if !running {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("cache job did not finish")
}

type failingTestSource struct{}

func (s *failingTestSource) Info(context.Context) source.SourceInfo {
	return source.SourceInfo{ID: "failing_test", Label: "Failing Test", Kind: "jsonl", Available: true}
}

func (s *failingTestSource) Overview(context.Context, stats.PeriodQuery) (stats.OverviewStats, error) {
	return stats.OverviewStats{}, nil
}

func (s *failingTestSource) Daily(context.Context, stats.PeriodQuery, ...stats.Granularity) (stats.DailyStats, error) {
	return stats.DailyStats{}, nil
}

func (s *failingTestSource) DailyDimension(context.Context, string, stats.PeriodQuery, ...stats.Granularity) (stats.DailyDimensionStats, error) {
	return stats.DailyDimensionStats{}, nil
}

func (s *failingTestSource) Models(context.Context, stats.PeriodQuery) (stats.ModelStats, error) {
	return stats.ModelStats{}, nil
}

func (s *failingTestSource) Tools(context.Context, stats.PeriodQuery) (stats.ToolStats, error) {
	return stats.ToolStats{}, nil
}

func (s *failingTestSource) Projects(context.Context, stats.PeriodQuery) (stats.ProjectStats, error) {
	return stats.ProjectStats{}, nil
}

func (s *failingTestSource) ProjectByID(context.Context, string, stats.PeriodQuery, int, int) (*stats.ProjectDetail, error) {
	return nil, nil
}

func (s *failingTestSource) Sessions(context.Context, stats.SessionQuery) (stats.SessionList, error) {
	return stats.SessionList{}, nil
}

func (s *failingTestSource) SessionByID(context.Context, string) (*stats.SessionDetail, error) {
	return nil, nil
}

func (s *failingTestSource) Messages(context.Context, stats.PeriodQuery, int, int, stats.MessageSort) (stats.MessageList, error) {
	return stats.MessageList{}, fmt.Errorf("synthetic collect failure")
}

func (s *failingTestSource) MessageByID(context.Context, string) (*stats.MessageDetail, error) {
	return nil, nil
}

func (s *failingTestSource) Config(context.Context) (stats.ConfigView, error) {
	return stats.ConfigView{}, nil
}

type toggleTestPreferences struct {
	disabled bool
	revision int64
}

func (p *toggleTestPreferences) SourceSettings(context.Context) (map[source.SourceID]bool, int64, error) {
	return map[source.SourceID]bool{source.SourceCodex: !p.disabled}, p.revision, nil
}
func TestDisabledSourceCannotSyncAndRetainsKnownIdentity(t *testing.T) {
	ctx := context.Background()
	cache := newTestCacheRuntime(t)
	reg := source.NewRegistry(source.SourceOpenCode)
	cache.registry = reg
	prefs := &toggleTestPreferences{disabled: true, revision: 1}
	if err := reg.ConfigurePreferences(prefs, cache.sourcePreferencesChanged); err != nil {
		t.Fatal(err)
	}
	src := codex.New(codex.Options{CodexHome: codexFixtureHome()})
	cache.rememberSourceAs(source.SourceCodex, src)
	reg.RegisterWithInfo(src, source.SourceInfo{ID: source.SourceCodex, Label: "Codex"})
	cache.runAutoSyncTick()
	if cache.isCached(source.SourceCodex) {
		t.Fatal("disabled source synced")
	}
	if _, err := cache.Sync(ctx, "codex", "incremental"); !errors.Is(err, source.ErrDisabledSource) {
		t.Fatalf("manual disabled sync: %v", err)
	}
	known := cache.knownSourceIDs()
	if len(known) != 1 || known[0] != "codex" {
		t.Fatal("disabled source became prunable")
	}
	prefs.disabled = false
	prefs.revision++
	reg.RefreshPreferences(ctx)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && !cache.isCached(source.SourceCodex) {
		time.Sleep(5 * time.Millisecond)
	}
	if !cache.isCached(source.SourceCodex) {
		t.Fatal("reenabling did not catch up")
	}
	cache.Close()
}

type cancellableConsolidationSource struct {
	source.Source
	started, cancelled chan struct{}
}

func (s *cancellableConsolidationSource) ConsolidationData(ctx context.Context, _ stats.PeriodQuery) (source.ConsolidationData, error) {
	close(s.started)
	<-ctx.Done()
	close(s.cancelled)
	return source.ConsolidationData{}, ctx.Err()
}

type emptySuccessfulSource struct{ failingTestSource }

func (s *emptySuccessfulSource) Info(context.Context) source.SourceInfo {
	return source.SourceInfo{ID: source.SourceQwenCode, Label: "Qwen", Kind: "jsonl", Available: true}
}
func (s *emptySuccessfulSource) Messages(context.Context, stats.PeriodQuery, int, int, stats.MessageSort) (stats.MessageList, error) {
	return stats.MessageList{}, nil
}

func TestDisablingCancelsActiveSourceAndContinuesOthersWithCacheRetained(t *testing.T) {
	ctx := context.Background()
	cache := newTestCacheRuntime(t)
	defer cache.Close()
	reg := source.NewRegistry(source.SourceOpenCode)
	cache.registry = reg
	settings, err := pricingalias.Open(ctx, filepath.Join(t.TempDir(), "settings.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer settings.Close()
	if err := reg.ConfigurePreferences(settings, cache.sourcePreferencesChanged); err != nil {
		t.Fatal(err)
	}
	raw := codex.New(codex.Options{CodexHome: codexFixtureHome()})
	cache.rememberSourceAs(source.SourceCodex, raw)
	reg.Register(raw)
	cache.runAutoSyncTick()
	before, err := cache.store.Overview(ctx, "codex", stats.PeriodQuery{Period: "all"})
	if err != nil || before.Requests == 0 {
		t.Fatalf("seed=%+v %v", before, err)
	}
	blocked := &cancellableConsolidationSource{Source: raw, started: make(chan struct{}), cancelled: make(chan struct{})}
	cache.rememberSourceAs(source.SourceCodex, blocked)
	reg.Register(blocked)
	other := &emptySuccessfulSource{}
	cache.rememberSourceAs(source.SourceQwenCode, other)
	reg.Register(other)
	if _, err := cache.Sync(ctx, "all", "rebuild"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-blocked.started:
	case <-time.After(3 * time.Second):
		t.Fatal("sync did not start")
	}
	if err := settings.SetSourceEnabled(ctx, source.SourceCodex, false); err != nil {
		t.Fatal(err)
	}
	if err := reg.RefreshPreferences(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-blocked.cancelled:
	case <-time.After(3 * time.Second):
		t.Fatal("active source was not cancelled")
	}
	waitForCacheJob(t, cache)
	if !cache.isCached(source.SourceQwenCode) {
		t.Fatal("other source was interrupted")
	}
	after, err := cache.store.Overview(ctx, "codex", stats.PeriodQuery{Period: "all"})
	if err != nil || after.Requests != before.Requests {
		t.Fatalf("retained cache=%+v %v", after, err)
	}
	for _, mode := range []string{"incremental", "rebuild"} {
		if _, err := cache.Sync(ctx, "codex", mode); !errors.Is(err, source.ErrDisabledSource) {
			t.Fatalf("disabled %s=%v", mode, err)
		}
	}
	if cache.NotifyPricingChange(ctx, source.SourceCodex) != web.PricingChangeStatusDisabled {
		t.Fatal("disabled source repriced")
	}
}
