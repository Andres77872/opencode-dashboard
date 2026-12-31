package cache

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"opencode-dashboard/internal/source"
	"opencode-dashboard/internal/stats"
)

type closeable interface {
	Close() error
}

// consolidationStaleness is how old the last successful consolidation may be
// before a read triggers a new background one: the 6h finality delay plus one
// hour, so there is at least one full newly finalizable clock hour. Between
// consolidations reads never touch the cache write path — the recent window
// is read live and merged.
const consolidationStaleness = DefaultSyncSafetyDelay + time.Hour

// fillRetryBackoff paces staleness re-checks and retries after a failed
// consolidation, so a persistently failing source is retried at most once a
// minute instead of on every read.
const fillRetryBackoff = time.Minute

// fillTimeout caps a background consolidation; it is detached from request
// contexts so a slow consolidation finishes instead of dying with the first
// request.
const fillTimeout = 10 * time.Minute

// gapMemoTTL is how long one live read of the recent gap may be reused by
// subsequent reads. A single dashboard request fans out into several
// aggregates (overview, trend, projects) that all need the same gap window;
// the memo collapses them into one pagination pass. Entries created within
// the TTL may be missed — the same staleness the live sources' own snapshot
// TTL already implies.
const gapMemoTTL = 2 * time.Second

// CachedSource implements source.Source by serving aggregate and list endpoints
// as a merge of the dashboard-owned SQLite cache (finalized hours, strictly
// before the hour-aligned cutoff) and a live read of the recent gap
// [cutoff, now). Detail/config endpoints delegate to the original live source
// so raw conversation content is never persisted.
//
// Reads never wait on consolidation: when the last successful sync is older
// than consolidationStaleness, a single-flight background consolidation is
// spawned and the read proceeds immediately with the cache+gap merge.
type CachedSource struct {
	store *Store
	live  source.Source
	info  source.SourceInfo

	fillCtx      context.Context
	fillCancel   context.CancelFunc
	enabledCheck func() bool

	freshMu       sync.Mutex
	fillDone      chan struct{} // non-nil while a fill is in flight
	nextFillCheck time.Time

	// gapMu guards the memoized unfiltered gap read (see gapMessages).
	gapMu         sync.Mutex
	gapRaw        gapData
	gapFrom       time.Time
	gapTo         time.Time
	gapRolling    bool
	gapCancel     context.CancelFunc
	gapAt         time.Time     // completion time of the memoized fetch; zero = empty
	gapInflight   chan struct{} // non-nil while a fetch is running (single-flight)
	gapGeneration uint64        // incremented on invalidation so in-flight stale fetches are not memoized
}

func WrapSource(store *Store, live source.Source) *CachedSource {
	info := source.SourceInfo{}
	if live != nil {
		info = live.Info(context.Background())
	}
	fillCtx, fillCancel := context.WithCancel(context.Background())
	return &CachedSource{store: store, live: live, info: info, fillCtx: fillCtx, fillCancel: fillCancel}
}

func (s *CachedSource) Info(ctx context.Context) source.SourceInfo {
	if s == nil {
		return source.SourceInfo{}
	}
	info := s.info
	if s.live != nil {
		info = s.live.Info(ctx)
	}
	return info
}

// ensureFresh triggers consolidation when it is due — it NEVER blocks the
// read. If the source's last successful sync is older than
// consolidationStaleness, a single-flight background consolidation is spawned
// (detached from the request context, so per-source request timeouts cannot
// kill it). The read proceeds immediately: the recent window is read live and
// merged, so nothing depends on the consolidation finishing. A consolidation
// never fails the read — errors roll back and surface via the cache status
// API.
func (s *CachedSource) ensureFresh(ctx context.Context) {
	if s == nil || s.store == nil || s.live == nil {
		return
	}
	s.freshMu.Lock()
	defer s.freshMu.Unlock()
	if s.enabledCheck != nil && !s.enabledCheck() {
		return
	}
	if s.fillDone != nil {
		return // consolidation already in flight
	}
	now := time.Now()
	if now.Before(s.nextFillCheck) {
		return
	}
	s.nextFillCheck = now.Add(fillRetryBackoff)
	lastSynced, err := s.store.LastSyncedMS(ctx, s.sourceID())
	if err == nil && lastSynced > 0 && now.Sub(time.UnixMilli(lastSynced)) < consolidationStaleness {
		return
	}
	done := make(chan struct{})
	s.fillDone = done
	go s.runFill(s.fillCtx, done)
}

func (s *CachedSource) runFill(parent context.Context, done chan struct{}) {
	ctx, cancel := context.WithTimeout(parent, fillTimeout)
	defer cancel()
	_, _ = s.store.SyncSourceWithOptions(ctx, s.live, SyncOptions{
		Mode:          SyncModeIncremental,
		Cutoff:        DefaultSafeCutoff(time.Now().UTC()),
		ReadTriggered: true,
	})
	s.freshMu.Lock()
	s.fillDone = nil
	close(done)
	s.freshMu.Unlock()
}

// rejectLiveOnlyFilter refuses model/provider-filtered reads when the whole
// window would be served live: live sources do not implement the predicate,
// so honoring the request would silently return unfiltered data.
func (s *CachedSource) rejectLiveOnlyFilter(pq stats.PeriodQuery) error {
	if filterFromPQ(pq).active() {
		return fmt.Errorf("%w: model/provider filters need consolidated cache data; source %q has not been consolidated yet", stats.ErrFilterUnavailable, s.sourceID())
	}
	return nil
}

func (s *CachedSource) sourceID() string {
	if s == nil {
		return ""
	}
	if s.info.ID != "" {
		return string(s.info.ID)
	}
	if s.live != nil {
		return string(s.live.Info(context.Background()).ID)
	}
	return ""
}

// split resolves the request window and divides it at the source's finality
// cutoff: the finalized part is served from the cache, the recent gap live.
func (s *CachedSource) split(ctx context.Context, pq stats.PeriodQuery) (splitWindows, error) {
	cutoff, err := s.store.LastSafeCutoff(ctx, s.sourceID())
	if err != nil {
		return splitWindows{}, err
	}
	return splitPeriod(pq, cutoff, time.Now().UTC())
}

// degradeGap handles a failed live read of the recent gap: the failure is
// logged, surfaced through the gap-state status API (rendered by the web
// layer as a per-source "recent data incomplete" warning), and the read
// proceeds with the consolidated cache data only — it never fails the
// request. The state self-heals: the next successful gapMessages clears it.
func (s *CachedSource) degradeGap(err error) gapData {
	// A browser abort is not a source failure. Recording it would leave a
	// misleading "recent data incomplete" warning behind after navigation or
	// React StrictMode cancels an obsolete request.
	if errors.Is(err, context.Canceled) {
		return gapData{}
	}
	s.store.logger.Warn("cache gap read failed; serving consolidated data only", "source", s.sourceID(), "error", err)
	s.store.recordGapState(s.sourceID(), fmt.Errorf("recent-window live read failed: %w", err))
	return gapData{}
}

// retryLiveOnce retries fn once on failure unless ctx is already done.
// Transient live-read failures (snapshot churn while a consolidation runs)
// usually clear immediately on a warm second pass.
func retryLiveOnce[T any](ctx context.Context, fn func() (T, error)) (T, error) {
	v, err := fn()
	if err != nil && ctx.Err() == nil {
		v, err = fn()
	}
	return v, err
}

// gapMessages returns the recent live window [livePQ.FromTime, livePQ.ToTime)
// with livePQ's model/provider predicate applied. The underlying unfiltered
// pagination is memoized per source for gapMemoTTL and fetched single-flight,
// so one request burst (overview + trend + projects, or parallel refresh
// fan-out) pages the live source once instead of once per aggregate.
func (s *CachedSource) gapMessages(ctx context.Context, sp splitWindows) (gapData, error) {
	livePQ := sp.livePQ
	f := filterFromPQ(livePQ)
	for {
		s.gapMu.Lock()
		// Two open-ended reads share the same short-lived view of "now".
		// A fixed upper bound must never serve a later or open-ended request.
		covered := s.gapTo.IsZero() || (!livePQ.ToTime.IsZero() && !s.gapTo.Before(livePQ.ToTime)) || (s.gapRolling && sp.rollingEnd)
		if covered && !s.gapAt.IsZero() && time.Since(s.gapAt) <= gapMemoTTL && !s.gapFrom.After(livePQ.FromTime) {
			g := filterGap(s.gapRaw, f, livePQ.FromTime, livePQ.ToTime)
			s.gapMu.Unlock()
			return g, nil
		}
		if s.gapInflight != nil {
			wait := s.gapInflight
			s.gapMu.Unlock()
			select {
			case <-wait:
				continue // re-check the memo; fall through to own fetch if unusable
			case <-ctx.Done():
				return gapData{}, ctx.Err()
			}
		}
		inflight := make(chan struct{})
		s.gapInflight = inflight
		generation := s.gapGeneration
		loadCtx, cancel := context.WithCancel(ctx)
		s.gapCancel = cancel
		s.gapMu.Unlock()

		raw, err := retryLiveOnce(loadCtx, func() (gapData, error) {
			return fetchGapRaw(loadCtx, s.live, livePQ)
		})
		cancel()

		s.gapMu.Lock()
		s.gapInflight = nil
		s.gapCancel = nil
		if err == nil && generation == s.gapGeneration {
			s.gapTo, s.gapRolling = livePQ.ToTime, sp.rollingEnd
			s.gapRaw, s.gapFrom, s.gapAt = raw, livePQ.FromTime, time.Now()
		}
		close(inflight)
		s.gapMu.Unlock()
		if err != nil {
			return gapData{}, err
		}
		s.store.recordGapState(s.sourceID(), nil)
		return filterGap(raw, f, livePQ.FromTime, livePQ.ToTime), nil
	}
}

func (s *CachedSource) Overview(ctx context.Context, pq stats.PeriodQuery) (stats.OverviewStats, error) {
	s.ensureFresh(ctx)
	sp, err := s.split(ctx, pq)
	if err != nil {
		return stats.OverviewStats{}, err
	}
	if !sp.hasCache {
		if err := s.rejectLiveOnlyFilter(pq); err != nil {
			return stats.OverviewStats{}, err
		}
		return s.live.Overview(ctx, sp.livePQ)
	}
	c, err := s.store.Overview(ctx, s.sourceID(), sp.cachePQ)
	if err != nil || !sp.hasLive {
		return c, err
	}
	gap, err := s.gapMessages(ctx, sp)
	if err != nil {
		gap = s.degradeGap(err)
	}
	return s.mergeOverview(ctx, sp, c, gap)
}

func (s *CachedSource) Daily(ctx context.Context, pq stats.PeriodQuery, granularity ...stats.Granularity) (stats.DailyStats, error) {
	s.ensureFresh(ctx)
	// Resolve granularity once so the cache and live halves agree.
	gran := stats.ResolveGranularity(pq, granularity...)
	sp, err := s.split(ctx, pq)
	if err != nil {
		return stats.DailyStats{}, err
	}
	if !sp.hasCache {
		if err := s.rejectLiveOnlyFilter(pq); err != nil {
			return stats.DailyStats{}, err
		}
		return s.live.Daily(ctx, sp.livePQ, gran)
	}
	c, err := s.store.Daily(ctx, s.sourceID(), sp.cachePQ, gran)
	if err != nil || !sp.hasLive {
		return c, err
	}
	gap, err := s.gapMessages(ctx, sp)
	if err != nil {
		gap = s.degradeGap(err)
	}
	return s.mergeDaily(ctx, sp, gran, c, gap)
}

func (s *CachedSource) DailyDimension(ctx context.Context, dimension string, pq stats.PeriodQuery, granularity ...stats.Granularity) (stats.DailyDimensionStats, error) {
	s.ensureFresh(ctx)
	// Resolve granularity once so the cache and live halves bucket identically
	// (the live gap query only carries time bounds, not the period preset).
	gran := stats.ResolveGranularity(pq, granularity...)
	sp, err := s.split(ctx, pq)
	if err != nil {
		return stats.DailyDimensionStats{}, err
	}
	if !sp.hasCache {
		return s.live.DailyDimension(ctx, dimension, sp.livePQ, gran)
	}
	c, err := s.store.DailyDimension(ctx, s.sourceID(), dimension, sp.cachePQ, gran)
	if err != nil || !sp.hasLive {
		return c, err
	}
	label := periodLabel(pq)
	if dimension == "tool" || dimension == "model" {
		gapDim, err := retryLiveOnce(ctx, func() (stats.DailyDimensionStats, error) {
			return s.live.DailyDimension(ctx, dimension, sp.livePQ, gran)
		})
		if err != nil {
			s.degradeGap(err)
			gapDim = stats.DailyDimensionStats{}
		}
		return mergeDailyDimension(s.sourceID(), dimension, label, gran, c, gapDim.Days, gapDim.CostStatus, gapDim.CostProvenance), nil
	}
	gap, err := s.gapMessages(ctx, sp)
	if err != nil {
		gap = s.degradeGap(err)
	}
	var projectOf map[string]stats.SessionEntry
	if dimension == "project" && len(gap.msgs) > 0 {
		gapSessions, err := fetchGapSessions(ctx, s.live, stats.SessionQuery{FromTime: sp.livePQ.FromTime, ToTime: sp.livePQ.ToTime})
		if err != nil {
			gap = s.degradeGap(err)
		} else {
			projectOf = make(map[string]stats.SessionEntry, len(gapSessions))
			for _, sess := range gapSessions {
				projectOf[sess.ID] = sess
			}
		}
	}
	rows := gapDimensionRows(s.sourceID(), dimension, gran, gap.msgs, projectOf)
	gapAgg := newBucketAgg()
	for _, entry := range gap.msgs {
		gapAgg.cost2.add(entry)
	}
	gapStatus, gapProv := gapAgg.cost2.result()
	return mergeDailyDimension(s.sourceID(), dimension, label, gran, c, rows, gapStatus, gapProv), nil
}

func (s *CachedSource) Models(ctx context.Context, pq stats.PeriodQuery) (stats.ModelStats, error) {
	s.ensureFresh(ctx)
	sp, err := s.split(ctx, pq)
	if err != nil {
		return stats.ModelStats{}, err
	}
	if !sp.hasCache {
		return s.live.Models(ctx, sp.livePQ)
	}
	c, err := s.store.Models(ctx, s.sourceID(), sp.cachePQ)
	if err != nil || !sp.hasLive {
		return c, err
	}
	gapModels, err := retryLiveOnce(ctx, func() (stats.ModelStats, error) {
		return s.live.Models(ctx, sp.livePQ)
	})
	if err != nil {
		s.degradeGap(err)
		return c, nil
	}
	// ModelStats does not expose the contributing session ids. Fetch the small
	// recent message window as well so sessions spanning the cache cutoff can
	// still be de-duplicated without using message-level tokens for usage.
	gap, err := s.gapMessages(ctx, sp)
	if err != nil {
		s.degradeGap(err)
		return c, nil
	}
	return s.mergeModels(ctx, sp, c, gapModels, gap)
}

func (s *CachedSource) Tools(ctx context.Context, pq stats.PeriodQuery) (stats.ToolStats, error) {
	s.ensureFresh(ctx)
	sp, err := s.split(ctx, pq)
	if err != nil {
		return stats.ToolStats{}, err
	}
	if !sp.hasCache {
		return s.live.Tools(ctx, sp.livePQ)
	}
	c, err := s.store.Tools(ctx, s.sourceID(), sp.cachePQ)
	if err != nil || !sp.hasLive {
		return c, err
	}
	gapTools, err := retryLiveOnce(ctx, func() (stats.ToolStats, error) {
		return s.live.Tools(ctx, sp.livePQ)
	})
	if err != nil {
		s.degradeGap(err)
		gapTools = stats.ToolStats{}
	}
	return mergeTools(s.sourceID(), c, gapTools), nil
}

func (s *CachedSource) Projects(ctx context.Context, pq stats.PeriodQuery) (stats.ProjectStats, error) {
	s.ensureFresh(ctx)
	sp, err := s.split(ctx, pq)
	if err != nil {
		return stats.ProjectStats{}, err
	}
	if !sp.hasCache {
		return s.live.Projects(ctx, sp.livePQ)
	}
	c, err := s.store.Projects(ctx, s.sourceID(), sp.cachePQ)
	if err != nil || !sp.hasLive {
		return c, err
	}
	gap, err := s.gapMessages(ctx, sp)
	var gapSessions []stats.SessionEntry
	if err == nil && len(gap.msgs) > 0 {
		gapSessions, err = fetchGapSessions(ctx, s.live, stats.SessionQuery{FromTime: sp.livePQ.FromTime, ToTime: sp.livePQ.ToTime})
	}
	if err != nil {
		gap = s.degradeGap(err)
		gapSessions = nil
	}
	return s.mergeProjects(ctx, sp, c, gap, gapSessions)
}

func (s *CachedSource) ProjectByID(ctx context.Context, id string, pq stats.PeriodQuery, page, limit int) (*stats.ProjectDetail, error) {
	s.ensureFresh(ctx)
	page, limit = normalizeProjectPage(page, limit)
	sp, err := s.split(ctx, pq)
	if err != nil {
		return nil, err
	}
	if !sp.hasCache {
		return s.live.ProjectByID(ctx, id, sp.livePQ, page, limit)
	}
	if !sp.hasLive {
		return s.store.ProjectByID(ctx, s.sourceID(), id, sp.cachePQ, page, limit)
	}
	// Aggregate part only; the merged recent-sessions page is rebuilt below.
	cacheDetail, err := s.store.ProjectByID(ctx, s.sourceID(), id, sp.cachePQ, 1, 1)
	if err != nil {
		return nil, err
	}
	gapSessions, err := fetchGapSessions(ctx, s.live, stats.SessionQuery{ProjectID: id, FromTime: sp.livePQ.FromTime, ToTime: sp.livePQ.ToTime})
	var gap gapData
	if err == nil {
		gap, err = s.gapMessages(ctx, sp)
	}
	if err != nil {
		s.degradeGap(err)
		return s.store.ProjectByID(ctx, s.sourceID(), id, sp.cachePQ, page, limit)
	}
	return s.mergeProjectDetail(ctx, sp, id, page, limit, cacheDetail, gap, gapSessions)
}

func (s *CachedSource) Sessions(ctx context.Context, query stats.SessionQuery) (stats.SessionList, error) {
	s.ensureFresh(ctx)
	if query.Page < 1 {
		query.Page = 1
	}
	if query.PageSize < 1 {
		query.PageSize = 20
	}
	if query.PageSize > 100 {
		query.PageSize = 100
	}
	if query.Sort == "" {
		query.Sort = stats.SessionSortNewest
	}
	pq := stats.PeriodQuery{Period: query.Period, From: query.From, To: query.To, FromTime: query.FromTime, ToTime: query.ToTime}
	sp, err := s.split(ctx, pq)
	if err != nil {
		return stats.SessionList{}, err
	}
	if !sp.hasCache {
		liveQuery := query
		liveQuery.FromTime = sp.livePQ.FromTime
		liveQuery.ToTime = sp.livePQ.ToTime
		return s.live.Sessions(ctx, liveQuery)
	}
	cacheQuery := query
	cacheQuery.ToTime = sp.cachePQ.ToTime
	if !sp.hasLive {
		return s.store.Sessions(ctx, s.sourceID(), cacheQuery)
	}
	gapQuery := query
	gapQuery.FromTime = sp.livePQ.FromTime
	gapQuery.ToTime = sp.livePQ.ToTime
	gapSessions, err := fetchGapSessions(ctx, s.live, gapQuery)
	var gap gapData
	if err == nil {
		gap, err = s.gapMessages(ctx, sp)
	}
	if err != nil {
		s.degradeGap(err)
		return s.store.Sessions(ctx, s.sourceID(), cacheQuery)
	}
	return s.mergeSessions(ctx, sp, query, cacheQuery, gapSessions, gap)
}

func (s *CachedSource) SessionByID(ctx context.Context, id string) (*stats.SessionDetail, error) {
	if s.live == nil {
		return s.store.SessionByID(ctx, s.sourceID(), id)
	}
	detail, liveErr := s.live.SessionByID(ctx, id)
	if liveErr == nil && detail != nil {
		return detail, nil
	}
	if liveErr != nil && ctx.Err() != nil {
		return nil, liveErr // the caller went away; nothing to serve
	}
	cached, err := s.store.SessionByID(ctx, s.sourceID(), id)
	if liveErr == nil {
		return cached, err
	}
	// The live read failed (a transcript scan that outlasted its budget, a
	// locked database). The consolidated index still describes the session,
	// so the view gets that instead of an error; only activity newer than the
	// last consolidation can be missing from it.
	if err != nil || cached == nil {
		return nil, liveErr
	}
	s.store.logger.Warn("live session read failed; serving the consolidated session", "source", s.sourceID(), "session", id, "error", liveErr)
	return cached, nil
}

func (s *CachedSource) Messages(ctx context.Context, pq stats.PeriodQuery, page, limit int, sort stats.MessageSort) (stats.MessageList, error) {
	s.ensureFresh(ctx)
	page, limit = normalizeMessagePage(page, limit)
	sp, err := s.split(ctx, pq)
	if err != nil {
		return stats.MessageList{}, err
	}
	if !sp.hasCache {
		if err := s.rejectLiveOnlyFilter(pq); err != nil {
			return stats.MessageList{}, err
		}
		return s.live.Messages(ctx, sp.livePQ, page, limit, sort)
	}
	if !sp.hasLive {
		return s.store.Messages(ctx, s.sourceID(), sp.cachePQ, page, limit, sort)
	}
	gap, err := s.gapMessages(ctx, sp)
	if err != nil {
		s.degradeGap(err)
		return s.store.Messages(ctx, s.sourceID(), sp.cachePQ, page, limit, sort)
	}
	return s.mergeMessages(ctx, sp, page, limit, sort, gap)
}

func (s *CachedSource) MessageByID(ctx context.Context, id string) (*stats.MessageDetail, error) {
	var liveErr error
	if s.live != nil {
		detail, err := s.live.MessageByID(ctx, id)
		if err == nil && detail != nil {
			return detail, nil
		}
		if err != nil && ctx.Err() != nil {
			return nil, err // the caller went away; nothing to serve
		}
		liveErr = err
	}
	// Content is never cached, so the index can only supply the message's
	// metadata: enough when the transcript is gone, or when the live read
	// failed and the alternative is an error.
	entry, err := s.store.MessageByID(ctx, s.sourceID(), id)
	if liveErr != nil && (err != nil || entry == nil) {
		return nil, liveErr
	}
	if err != nil || entry == nil {
		return nil, err
	}
	if liveErr != nil {
		s.store.logger.Warn("live message read failed; serving the indexed message without content", "source", s.sourceID(), "message", id, "error", liveErr)
	}
	return &stats.MessageDetail{
		MessageEntry: *entry,
		Content: stats.MessageContent{
			TextParts:      []stats.MessagePart{},
			ReasoningParts: []stats.MessagePart{},
			ToolParts:      []stats.ToolPart{},
		},
	}, nil
}

func (s *CachedSource) Config(ctx context.Context) (stats.ConfigView, error) {
	return s.live.Config(ctx)
}

func (s *CachedSource) PricingCatalog(ctx context.Context) source.PricingCatalog {
	if s != nil && s.live != nil {
		if catalogSource, ok := s.live.(source.PricingCatalogSource); ok {
			return catalogSource.PricingCatalog(ctx)
		}
	}
	return source.PricingCatalog{
		SourceID: source.SourceID(s.sourceID()),
		Models:   []source.PricingCatalogModel{},
	}
}

// BasePricingCatalog forwards the alias-free catalog. The registry hands out
// these wrappers, so without this passthrough the catalog index would see no
// bundled rates and every cross-source alias would fail to resolve.
func (s *CachedSource) BasePricingCatalog(ctx context.Context) source.PricingCatalog {
	if s != nil && s.live != nil {
		if base, ok := s.live.(source.BasePricingCatalogSource); ok {
			return base.BasePricingCatalog(ctx)
		}
	}
	return source.PricingCatalog{
		SourceID: source.SourceID(s.sourceID()),
		Models:   []source.PricingCatalogModel{},
	}
}

func (s *CachedSource) ResolvePricing(ctx context.Context, providerID, modelID string) source.PricingResolution {
	if s != nil && s.live != nil {
		if catalogSource, ok := s.live.(source.PricingCatalogSource); ok {
			return catalogSource.ResolvePricing(ctx, providerID, modelID)
		}
	}
	return source.PricingResolution{
		SourceID:   source.SourceID(s.sourceID()),
		ProviderID: providerID,
		ModelID:    modelID,
		Kind:       source.PricingResolutionUnavailable,
	}
}

func (s *CachedSource) Invalidate() {
	if s == nil {
		return
	}
	if s.live != nil {
		if invalidator, ok := s.live.(source.PricingInvalidator); ok {
			invalidator.Invalidate()
		}
	}
	s.gapMu.Lock()
	if s.gapCancel != nil {
		s.gapCancel()
	}
	s.gapGeneration++
	s.gapRaw = gapData{}
	s.gapFrom = time.Time{}
	s.gapAt = time.Time{}
	s.gapMu.Unlock()
}

func (s *CachedSource) Close() error {
	if s == nil {
		return nil
	}
	s.Invalidate()
	// Cancel and reap any in-flight background fill before closing the store,
	// so the fill goroutine never races a closing database.
	s.freshMu.Lock()
	if s.fillCancel != nil {
		s.fillCancel()
	}
	done := s.fillDone
	s.freshMu.Unlock()
	if done != nil {
		<-done
	}
	if s.live != nil {
		if closer, ok := s.live.(closeable); ok {
			return closer.Close()
		}
	}
	return nil
}

// SetEnabledCheck gates detached refreshes as well as registry-owned jobs.
func (s *CachedSource) SetEnabledCheck(check func() bool) {
	s.freshMu.Lock()
	s.enabledCheck = check
	s.freshMu.Unlock()
}
func (s *CachedSource) SetParticipation(enabled bool) {
	if !enabled {
		s.Invalidate()
	}
	s.freshMu.Lock()
	defer s.freshMu.Unlock()
	if s.fillCancel != nil {
		s.fillCancel()
	}
	if enabled {
		s.fillCtx, s.fillCancel = context.WithCancel(context.Background())
		s.nextFillCheck = time.Time{}
	}
}
