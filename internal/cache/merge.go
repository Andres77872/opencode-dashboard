package cache

import (
	"context"
	"fmt"
	"sort"
	"time"

	"opencode-dashboard/internal/stats"
)

const hourKeyFormat = "2006-01-02T15:04:05Z"

// splitWindows describes how one request window divides at the finality
// cutoff: [start, cutEnd) is served from the cache, [gapStart, end) live.
type splitWindows struct {
	rollingEnd bool
	cachePQ    stats.PeriodQuery
	livePQ     stats.PeriodQuery
	hasCache   bool
	hasLive    bool
	start      time.Time // zero when the window has no explicit lower bound ("all")
	cutoff     time.Time
	end        time.Time
}

// cacheWindowMs is the [start, end) millisecond window the cache half covers,
// for dedup queries against message_index.
func (sp splitWindows) cacheWindowMs() (int64, int64) {
	end := sp.end
	if !sp.cutoff.IsZero() && sp.cutoff.Before(end) {
		end = sp.cutoff
	}
	return timeToMillis(sp.start), end.UnixMilli()
}

func (sp splitWindows) gapStart() time.Time {
	gapStart := sp.cutoff
	if sp.start.After(gapStart) {
		gapStart = sp.start
	}
	return gapStart
}

// splitPeriod resolves pq to [start, end) the same way the cache and live
// window code does, then splits it at the cutoff. A zero cutoff (source never
// consolidated) yields live-only. now is a parameter for testability.
func splitPeriod(pq stats.PeriodQuery, cutoff, now time.Time) (splitWindows, error) {
	now = now.UTC()
	sp := splitWindows{cutoff: cutoff}
	var start, end time.Time
	switch {
	case !pq.FromTime.IsZero():
		start = pq.FromTime.UTC()
		end = now
		if !pq.ToTime.IsZero() {
			end = pq.ToTime.UTC()
		}
	case pq.From != "":
		from, err := time.ParseInLocation("2006-01-02", pq.From, time.UTC)
		if err != nil {
			return splitWindows{}, fmt.Errorf("invalid from date %q: expected YYYY-MM-DD format", pq.From)
		}
		start = from
		end = now
		if pq.To != "" {
			parsed, err := time.ParseInLocation("2006-01-02", pq.To, time.UTC)
			if err != nil {
				return splitWindows{}, fmt.Errorf("invalid to date %q: expected YYYY-MM-DD format", pq.To)
			}
			end = parsed.AddDate(0, 0, 1)
		}
		if !pq.ToTime.IsZero() && pq.ToTime.UTC().Before(end) {
			end = pq.ToTime.UTC()
		}
	default:
		period := pq.Period
		if period == "" {
			period = "7d"
		}
		if period == "all" {
			end = now
		} else if hours, ok := stats.HourPresetHours(period); ok {
			start = now.Add(-time.Duration(hours) * time.Hour)
			end = now
		} else {
			n, ok := map[string]int{"1d": 1, "7d": 7, "14d": 14, "30d": 30, "1y": 365}[period]
			if !ok {
				return splitWindows{}, stats.InvalidPeriodError(period)
			}
			end = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, 1)
			start = end.AddDate(0, 0, -n)
		}
		if !pq.ToTime.IsZero() && pq.ToTime.UTC().Before(end) {
			end = pq.ToTime.UTC()
		}
	}
	sp.start, sp.end = start, end
	sp.rollingEnd = pq.ToTime.IsZero() && pq.To == "" && end.Equal(now)

	if cutoff.IsZero() {
		sp.hasLive = true
		sp.livePQ = pq
		return sp, nil
	}
	cacheEnd := end
	if cutoff.Before(cacheEnd) {
		cacheEnd = cutoff
	}
	sp.hasCache = start.Before(cacheEnd)
	sp.hasLive = end.After(cutoff)
	if !sp.hasCache && !sp.hasLive {
		// Degenerate/empty window: serve it from the cache so the response
		// keeps the cache-backed shape (empty results).
		sp.hasCache = true
	}
	if sp.hasCache {
		sp.cachePQ = pq
		if sp.cachePQ.ToTime.IsZero() || cutoff.Before(sp.cachePQ.ToTime) {
			sp.cachePQ.ToTime = cutoff
		}
	}
	if sp.hasLive {
		sp.livePQ = pq
		sp.livePQ.FromTime = sp.gapStart()
		sp.livePQ.ToTime = end
	}
	return sp, nil
}

// gapData is the recent window fetched live: every message in [gapStart, end),
// with list-level cost status patched into entries that lack one (mirroring
// collectMessagesAndTools). A failed live fetch degrades to an empty gap.
type gapData struct {
	msgs       []stats.MessageEntry
	listStatus stats.CostStatus
	listProv   *stats.CostProvenance
	total      int64
}

func fetchGapMessages(ctx context.Context, live sourceReader, pq stats.PeriodQuery) (gapData, error) {
	raw, err := fetchGapRaw(ctx, live, pq)
	if err != nil {
		return gapData{}, err
	}
	return filterGap(raw, filterFromPQ(pq), pq.FromTime, pq.ToTime), nil
}

// fetchGapRaw pages the live source's whole [pq.FromTime, pq.ToTime) window
// unfiltered, patching list-level cost status into entries that lack one
// (mirroring collectMessagesAndTools). Live sources do not implement model
// filtering, so the predicate is applied afterwards by filterGap — keeping
// the raw result reusable across differently-filtered requests.
func fetchGapRaw(ctx context.Context, live sourceReader, pq stats.PeriodQuery) (gapData, error) {
	pq.Model, pq.Provider = "", ""
	var g gapData
	for page := 1; ; page++ {
		list, err := live.Messages(ctx, pq, page, syncPageSize, syncSort)
		if err != nil {
			return gapData{}, err
		}
		if page == 1 {
			g.listStatus, g.listProv = list.CostStatus, list.CostProvenance
		}
		for _, entry := range list.Messages {
			if entry.CostStatus == "" && entry.Role == "assistant" {
				entry.CostStatus = list.CostStatus
				entry.CostProvenance = list.CostProvenance
			}
			g.msgs = append(g.msgs, entry)
		}
		if len(list.Messages) == 0 || int64(page*list.PageSize) >= list.Total {
			break
		}
	}
	g.total = int64(len(g.msgs))
	return g, nil
}

// filterGap narrows a raw gap to the model/provider predicate and the
// [from, to) window. A memoized raw gap may cover a wider window than the
// request (older from, or entries that arrived before a narrower to), so the
// bounds are re-applied here; zero bounds are open.
func filterGap(raw gapData, f modelFilter, from, to time.Time) gapData {
	g := gapData{listStatus: raw.listStatus, listProv: raw.listProv}
	for _, entry := range raw.msgs {
		if !from.IsZero() && entry.TimeCreated.Before(from) {
			continue
		}
		if !to.IsZero() && !entry.TimeCreated.Before(to) {
			continue
		}
		if !f.matches(entry) {
			continue
		}
		g.msgs = append(g.msgs, entry)
	}
	g.total = int64(len(g.msgs))
	return g
}

func fetchGapSessions(ctx context.Context, live sourceReader, query stats.SessionQuery) ([]stats.SessionEntry, error) {
	return retryLiveOnce(ctx, func() ([]stats.SessionEntry, error) {
		return fetchGapSessionsOnce(ctx, live, query)
	})
}

func fetchGapSessionsOnce(ctx context.Context, live sourceReader, query stats.SessionQuery) ([]stats.SessionEntry, error) {
	query.PageSize = syncPageSize
	if query.Sort == "" {
		query.Sort = stats.SessionSortOldest
	}
	entries := make([]stats.SessionEntry, 0)
	for page := 1; ; page++ {
		query.Page = page
		list, err := live.Sessions(ctx, query)
		if err != nil {
			return nil, err
		}
		entries = append(entries, list.Sessions...)
		if len(list.Sessions) == 0 || int64(page*list.PageSize) >= list.Total {
			break
		}
	}
	return entries, nil
}

// sourceReader is the subset of source.Source the merge layer reads from.
type sourceReader interface {
	Messages(ctx context.Context, pq stats.PeriodQuery, page, limit int, sort stats.MessageSort) (stats.MessageList, error)
	Sessions(ctx context.Context, query stats.SessionQuery) (stats.SessionList, error)
}

// ---- cost status / provenance merging ----

type costAgg struct {
	reported int64
	computed int64
	missing  int64
	estimate int64 // part of computed
	statuses map[stats.CostStatus]int64
	metadata stats.CostProvenance
	// noteConflict drops the aggregate note once requests disagree: a
	// per-request rationale ("Fast was requested") is wrong for the whole.
	noteConflict bool
}

func (c *costAgg) add(entry stats.MessageEntry) {
	if entry.Role != "assistant" || entry.CostStatus == "" {
		return
	}
	if c.statuses == nil {
		c.statuses = make(map[stats.CostStatus]int64)
	}
	c.statuses[entry.CostStatus]++
	if entry.CostStatus.IsEstimate() {
		c.estimate++
	}
	switch entry.CostStatus {
	case stats.CostReported:
		c.reported++
	case stats.CostMissing:
		c.missing++
	default:
		c.computed++
	}
	mergeCostMetadata(&c.metadata, entry.CostProvenance)
	if p := entry.CostProvenance; p != nil && p.Note != "" && p.Note != c.metadata.Note {
		c.noteConflict = true
	}
}

// result mirrors costSummaryWhere: single status passes through, several mix.
func (c *costAgg) result() (stats.CostStatus, *stats.CostProvenance) {
	total := c.reported + c.computed + c.missing
	if total == 0 {
		return "", nil
	}
	status := stats.CostMixed
	if len(c.statuses) == 1 {
		for only := range c.statuses {
			status = only
		}
	}
	result := c.metadata
	result.Status = status
	if result.Currency == "" {
		result.Currency = "USD"
	}
	result.MissingCount = c.missing
	result.ComputedCount = c.computed
	result.ReportedCount = c.reported
	result.EstimatedCount = c.estimate
	if c.noteConflict {
		result.Note = ""
	}
	return status, &result
}

func mergeCostMetadata(dst *stats.CostProvenance, src *stats.CostProvenance) {
	if dst == nil || src == nil {
		return
	}
	if dst.Currency == "" {
		dst.Currency = src.Currency
	}
	if dst.PricingSnapshotID == "" {
		dst.PricingSnapshotID = src.PricingSnapshotID
	}
	if dst.PricingSource == "" {
		dst.PricingSource = src.PricingSource
	}
	// First note wins, like the pricing fields. Concatenating distinct notes
	// grew without bound when request notes alternated (A; B; A; B; ...).
	if dst.Note == "" {
		dst.Note = src.Note
	}
}

func mergeCost(aStatus stats.CostStatus, aProv *stats.CostProvenance, bStatus stats.CostStatus, bProv *stats.CostProvenance) (stats.CostStatus, *stats.CostProvenance) {
	if bStatus == "" && bProv == nil {
		return aStatus, aProv
	}
	if aStatus == "" && aProv == nil {
		return bStatus, bProv
	}
	status := aStatus
	if aStatus != bStatus {
		status = stats.CostMixed
	}
	prov := &stats.CostProvenance{Status: status}
	for _, p := range []*stats.CostProvenance{aProv, bProv} {
		if p == nil {
			continue
		}
		prov.MissingCount += p.MissingCount
		prov.ComputedCount += p.ComputedCount
		prov.ReportedCount += p.ReportedCount
		prov.EstimatedCount += p.EstimatedCount
		mergeCostMetadata(prov, p)
	}
	if prov.Currency == "" {
		prov.Currency = "USD"
	}
	prov.Status = status
	return status, prov
}

// ---- gap aggregation ----

type bucketAgg struct {
	messages, requests                              int64
	usageRecorded, usageRecovered, usageUnavailable int64
	unavailableReasons                              stats.UsageUnavailableReasons
	traceObserved, traceInferred                    int64
	cost                                            float64
	tokens                                          stats.TokenStats
	sessions                                        map[string]bool
	cost2                                           costAgg
}

func newBucketAgg() *bucketAgg {
	return &bucketAgg{sessions: make(map[string]bool)}
}

func (b *bucketAgg) add(entry stats.MessageEntry) {
	b.messages++
	if entry.Role == "assistant" {
		b.requests++
		switch entry.UsageStatus {
		case stats.UsageStatusRecorded:
			b.usageRecorded++
		case stats.UsageStatusRecovered:
			b.usageRecovered++
		case stats.UsageStatusUnavailable:
			b.usageUnavailable++
			switch entry.UsageUnavailableReason {
			case stats.UsageUnavailableCancelled:
				b.unavailableReasons.Cancelled++
			case stats.UsageUnavailableInterrupted:
				b.unavailableReasons.Interrupted++
			case stats.UsageUnavailableFailed:
				b.unavailableReasons.Failed++
			default:
				b.unavailableReasons.Unknown++
			}
		}
		switch entry.RequestTrace {
		case stats.RequestTraceObserved:
			b.traceObserved++
		case stats.RequestTraceInferred:
			b.traceInferred++
		}
	}
	b.cost += entry.Cost
	if entry.Tokens != nil {
		addTokens(&b.tokens, *entry.Tokens)
	}
	if entry.SessionID != "" {
		b.sessions[entry.SessionID] = true
	}
	b.cost2.add(entry)
}

func (b *bucketAgg) requestAccounting() *stats.RequestAccounting {
	unknownTrace := b.requests - b.traceObserved - b.traceInferred
	if unknownTrace < 0 {
		unknownTrace = 0
	}
	return stats.NewRequestAccountingWithReasons(
		b.usageRecorded, b.usageRecovered, b.usageUnavailable,
		b.traceObserved, b.traceInferred, unknownTrace,
		b.unavailableReasons,
	)
}

func (b *bucketAgg) sessionIDs() []string {
	ids := make([]string, 0, len(b.sessions))
	for id := range b.sessions {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func addTokens(dst *stats.TokenStats, src stats.TokenStats) {
	dst.Input += src.Input
	dst.Output += src.Output
	dst.Reasoning += src.Reasoning
	dst.Cache.Read += src.Cache.Read
	dst.Cache.Write += src.Cache.Write
}

func dayKey(t time.Time) string {
	return t.UTC().Format("2006-01-02")
}

func hourKey(t time.Time) string {
	return t.UTC().Truncate(time.Hour).Format(hourKeyFormat)
}

// aggregateGap groups gap messages by key (use a constant key for totals).
func aggregateGap(msgs []stats.MessageEntry, keyOf func(stats.MessageEntry) (string, bool)) map[string]*bucketAgg {
	buckets := make(map[string]*bucketAgg)
	for _, entry := range msgs {
		key, ok := keyOf(entry)
		if !ok {
			continue
		}
		b := buckets[key]
		if b == nil {
			b = newBucketAgg()
			buckets[key] = b
		}
		b.add(entry)
	}
	return buckets
}

func allKey(stats.MessageEntry) (string, bool) { return "", true }

// ---- per-endpoint merges ----

func (s *CachedSource) mergeOverview(ctx context.Context, sp splitWindows, c stats.OverviewStats, gap gapData) (stats.OverviewStats, error) {
	out := c
	if len(gap.msgs) == 0 {
		return out, nil
	}
	agg := newBucketAgg()
	gapDays := make(map[string]bool)
	for _, entry := range gap.msgs {
		agg.add(entry)
		gapDays[dayKey(entry.TimeCreated)] = true
	}
	out.Messages += agg.messages
	out.Requests += agg.requests
	out.Cost += agg.cost
	addTokens(&out.Tokens, agg.tokens)

	startMs, endMs := sp.cacheWindowMs()
	// The cache-side dedup checks must see the same filtered population as
	// the merged halves.
	msgWhere, msgArgs := filterFromPQ(sp.cachePQ).messageWhere()
	overlap, err := s.store.distinctSessionOverlap(ctx, s.sourceID(), startMs, endMs, agg.sessionIDs(), msgWhere, msgArgs)
	if err != nil {
		return out, err
	}
	out.Sessions = c.Sessions + int64(len(agg.sessions)) - overlap

	// Only the cutoff's calendar day can be active on both sides of the split.
	addDays := len(gapDays)
	boundary := dayKey(sp.cutoff)
	if gapDays[boundary] {
		lo := dayStartMs(boundary)
		if startMs > lo {
			lo = startMs
		}
		active, err := s.store.hasActivity(ctx, s.sourceID(), lo, endMs, msgWhere, msgArgs)
		if err != nil {
			return out, err
		}
		if active {
			addDays--
		}
	}
	out.Days = c.Days + addDays
	if out.Days > 0 {
		out.CostPerDay = out.Cost / float64(out.Days)
	} else {
		out.CostPerDay = 0
	}
	gapStatus, gapProv := agg.cost2.result()
	out.CostStatus, out.CostProvenance = mergeCost(c.CostStatus, c.CostProvenance, gapStatus, gapProv)
	cacheAccounting := c.RequestAccounting
	if c.Requests == 0 {
		cacheAccounting = nil
	}
	out.RequestAccounting = requestAccountingForSource(s.sourceID(), stats.MergeRequestAccounting(cacheAccounting, agg.requestAccounting()))
	return out, nil
}

func (s *CachedSource) mergeDaily(ctx context.Context, sp splitWindows, gran stats.Granularity, c stats.DailyStats, gap gapData) (stats.DailyStats, error) {
	sourceID := s.sourceID()
	out := stats.DailyStats{SourceID: sourceID, Granularity: gran}

	if gran == stats.GranularityHour {
		// The cutoff is hour-aligned in steady state, so buckets come whole
		// from one half. A pre-v4 cache can briefly carry a non-aligned
		// cutoff; its single spanning bucket merges additively (cache rows
		// are strictly before the cutoff, gap rows at/after it, so messages
		// and cost cannot double count; sessions may transiently over-count
		// in that one bucket).
		byKey := make(map[string]stats.DayStats, len(c.Days))
		for _, d := range c.Days {
			byKey[d.Date] = d
		}
		gapBuckets := aggregateGap(gap.msgs, func(e stats.MessageEntry) (string, bool) {
			return hourKey(e.TimeCreated), true
		})
		rangeStart := sp.start
		if rangeStart.IsZero() {
			if len(c.Days) > 0 {
				if t, err := time.Parse(hourKeyFormat, c.Days[0].Date); err == nil {
					rangeStart = t
				}
			}
			if rangeStart.IsZero() {
				rangeStart = sp.gapStart()
			}
		}
		rangeStart = rangeStart.UTC().Truncate(time.Hour)
		end := sp.end
		if !end.After(rangeStart) {
			end = rangeStart.Add(time.Hour)
		}
		days := make([]stats.DayStats, 0)
		for t := rangeStart; t.Before(end); t = t.Add(time.Hour) {
			key := t.Format(hourKeyFormat)
			bucketEnd := t.Add(time.Hour)
			switch {
			case !bucketEnd.After(sp.cutoff): // bucket entirely consolidated
				if d, ok := byKey[key]; ok {
					days = append(days, d)
				} else {
					days = append(days, stats.DayStats{SourceID: sourceID, Date: key})
				}
			case !t.Before(sp.cutoff): // bucket entirely in the live gap
				if b, ok := gapBuckets[key]; ok {
					days = append(days, dayStatsFromAgg(sourceID, key, b))
				} else {
					days = append(days, stats.DayStats{SourceID: sourceID, Date: key})
				}
			default: // bucket spans a non-aligned legacy cutoff
				day := stats.DayStats{SourceID: sourceID, Date: key}
				if d, ok := byKey[key]; ok {
					day = d
				}
				if b, ok := gapBuckets[key]; ok {
					day.Sessions += int64(len(b.sessions))
					day.Messages += b.messages
					day.Requests += b.requests
					day.Cost += b.cost
					addTokens(&day.Tokens, b.tokens)
					gapStatus, gapProv := b.cost2.result()
					day.CostStatus, day.CostProvenance = mergeCost(day.CostStatus, day.CostProvenance, gapStatus, gapProv)
					day.RequestAccounting = stats.MergeRequestAccounting(day.RequestAccounting, b.requestAccounting())
				}
				days = append(days, day)
			}
		}
		out.Days = days
		gapAgg := newBucketAgg()
		for _, entry := range gap.msgs {
			gapAgg.cost2.add(entry)
			_ = entry
		}
		gapStatus, gapProv := gapAgg.cost2.result()
		out.CostStatus, out.CostProvenance = mergeCost(c.CostStatus, c.CostProvenance, gapStatus, gapProv)
		out.RequestAccounting = dailyRequestAccounting(sourceID, out.Days)
		return out, nil
	}

	// Day granularity: merge per date; only the cutoff's date can span both
	// halves and needs the distinct-session dedup.
	byDate := make(map[string]stats.DayStats, len(c.Days))
	for _, d := range c.Days {
		byDate[d.Date] = d
	}
	gapBuckets := aggregateGap(gap.msgs, func(e stats.MessageEntry) (string, bool) {
		return dayKey(e.TimeCreated), true
	})
	startMs, endMs := sp.cacheWindowMs()
	boundary := dayKey(sp.cutoff)
	merged := make(map[string]stats.DayStats)
	for date, d := range byDate {
		merged[date] = d
	}
	for date, b := range gapBuckets {
		cacheDay, hadCache := merged[date]
		day := cacheDay
		if !hadCache {
			day = stats.DayStats{SourceID: sourceID, Date: date}
		}
		day.Messages += b.messages
		day.Requests += b.requests
		day.Cost += b.cost
		addTokens(&day.Tokens, b.tokens)
		gapSessions := int64(len(b.sessions))
		if date == boundary && hadCache {
			lo := dayStartMs(date)
			if startMs > lo {
				lo = startMs
			}
			msgWhere, msgArgs := filterFromPQ(sp.cachePQ).messageWhere()
			overlap, err := s.store.distinctSessionOverlap(ctx, sourceID, lo, endMs, b.sessionIDs(), msgWhere, msgArgs)
			if err != nil {
				return out, err
			}
			day.Sessions = cacheDay.Sessions + gapSessions - overlap
		} else {
			day.Sessions += gapSessions
		}
		gapStatus, gapProv := b.cost2.result()
		day.CostStatus, day.CostProvenance = mergeCost(cacheDay.CostStatus, cacheDay.CostProvenance, gapStatus, gapProv)
		day.RequestAccounting = stats.MergeRequestAccounting(cacheDay.RequestAccounting, b.requestAccounting())
		merged[date] = day
	}

	rangeStart := sp.start
	if rangeStart.IsZero() {
		rangeStart = earliestDate(merged)
		if rangeStart.IsZero() {
			rangeStart = sp.gapStart()
		}
	}
	days := make([]stats.DayStats, 0)
	for t := utcDay(rangeStart); t.Before(sp.end); t = t.AddDate(0, 0, 1) {
		key := t.Format("2006-01-02")
		if d, ok := merged[key]; ok {
			days = append(days, d)
		} else {
			days = append(days, stats.DayStats{SourceID: sourceID, Date: key})
		}
	}
	out.Days = days
	gapAgg := newBucketAgg()
	for _, entry := range gap.msgs {
		gapAgg.cost2.add(entry)
	}
	gapStatus, gapProv := gapAgg.cost2.result()
	out.CostStatus, out.CostProvenance = mergeCost(c.CostStatus, c.CostProvenance, gapStatus, gapProv)
	out.RequestAccounting = dailyRequestAccounting(sourceID, out.Days)
	return out, nil
}

func dayStatsFromAgg(sourceID, date string, b *bucketAgg) stats.DayStats {
	d := stats.DayStats{SourceID: sourceID, Date: date, Sessions: int64(len(b.sessions)), Messages: b.messages, Requests: b.requests, Cost: b.cost, Tokens: b.tokens, RequestAccounting: b.requestAccounting()}
	d.CostStatus, d.CostProvenance = b.cost2.result()
	return d
}

func earliestDate(byDate map[string]stats.DayStats) time.Time {
	var min time.Time
	for date := range byDate {
		t, err := time.ParseInLocation("2006-01-02", date, time.UTC)
		if err != nil {
			continue
		}
		if min.IsZero() || t.Before(min) {
			min = t
		}
	}
	return min
}

func (s *CachedSource) mergeModels(ctx context.Context, sp splitWindows, c, live stats.ModelStats, gap gapData) (stats.ModelStats, error) {
	out := stats.ModelStats{SourceID: s.sourceID()}
	type modelKey struct{ provider, model string }
	gapByKey := make(map[modelKey]*bucketAgg)
	for _, entry := range gap.msgs {
		if entry.Role != "assistant" || entry.ModelID == "" {
			continue
		}
		key := modelKey{provider: entry.ProviderID, model: entry.ModelID}
		b := gapByKey[key]
		if b == nil {
			b = newBucketAgg()
			gapByKey[key] = b
		}
		b.add(entry)
	}

	startMs, endMs := sp.cacheWindowMs()
	merged := make(map[modelKey]stats.ModelEntry, len(c.Models))
	for _, entry := range c.Models {
		merged[modelKey{provider: entry.ProviderID, model: entry.ModelID}] = entry
	}
	for _, gapEntry := range live.Models {
		key := modelKey{provider: gapEntry.ProviderID, model: gapEntry.ModelID}
		b := gapByKey[key]
		entry, hadCache := merged[key]
		if !hadCache {
			entry = stats.ModelEntry{SourceID: s.sourceID(), ModelID: key.model, ProviderID: key.provider}
		}
		entry.Messages += gapEntry.Messages
		entry.Cost += gapEntry.Cost
		addTokens(&entry.Tokens, gapEntry.Tokens)
		gapSessions := gapEntry.Sessions
		if hadCache && entry.Sessions > 0 {
			var overlap int64
			if b != nil {
				var err error
				overlap, err = s.store.distinctSessionOverlap(ctx, s.sourceID(), startMs, endMs, b.sessionIDs(),
					"AND role = 'assistant' AND COALESCE(model_id, '') = ? AND COALESCE(provider_id, '') = ?", []any{key.model, key.provider})
				if err != nil {
					return out, err
				}
			}
			entry.Sessions = entry.Sessions + gapSessions - overlap
		} else {
			entry.Sessions += gapSessions
		}
		entry.CostStatus, entry.CostProvenance = mergeCost(
			entry.CostStatus, entry.CostProvenance,
			gapEntry.CostStatus, gapEntry.CostProvenance,
		)
		entry.AvgTokensPerMessage, entry.AvgTokensPerSession = nil, nil
		setModelAverages(&entry)
		merged[key] = entry
	}
	models := make([]stats.ModelEntry, 0, len(merged))
	for _, entry := range merged {
		models = append(models, entry)
	}
	sort.Slice(models, func(i, j int) bool {
		if models[i].Cost != models[j].Cost {
			return models[i].Cost > models[j].Cost
		}
		if models[i].Messages != models[j].Messages {
			return models[i].Messages > models[j].Messages
		}
		return models[i].ModelID < models[j].ModelID
	})
	out.Models = models
	out.CostStatus, out.CostProvenance = mergeCost(c.CostStatus, c.CostProvenance, live.CostStatus, live.CostProvenance)
	return out, nil
}

// mergeTools merges by tool name. Per-tool session counts are summed — a
// session whose tool calls span the cutoff counts once per half (documented
// over-count; per-tool gap session ids are not cheaply obtainable).
func mergeTools(sourceID string, c, gap stats.ToolStats) stats.ToolStats {
	merged := make(map[string]stats.ToolEntry, len(c.Tools))
	for _, entry := range c.Tools {
		merged[entry.Name] = entry
	}
	for _, entry := range gap.Tools {
		existing, ok := merged[entry.Name]
		if !ok {
			entry.SourceID = sourceID
			merged[entry.Name] = entry
			continue
		}
		existing.Invocations += entry.Invocations
		existing.Successes += entry.Successes
		existing.Failures += entry.Failures
		existing.Sessions += entry.Sessions
		merged[entry.Name] = existing
	}
	tools := make([]stats.ToolEntry, 0, len(merged))
	for _, entry := range merged {
		tools = append(tools, entry)
	}
	sort.Slice(tools, func(i, j int) bool {
		if tools[i].Invocations != tools[j].Invocations {
			return tools[i].Invocations > tools[j].Invocations
		}
		return tools[i].Name < tools[j].Name
	})
	return stats.ToolStats{SourceID: sourceID, Tools: tools}
}

func (s *CachedSource) mergeProjects(ctx context.Context, sp splitWindows, c stats.ProjectStats, gap gapData, gapSessions []stats.SessionEntry) (stats.ProjectStats, error) {
	out := stats.ProjectStats{SourceID: s.sourceID()}
	projectOf := make(map[string]stats.SessionEntry, len(gapSessions))
	for _, sess := range gapSessions {
		projectOf[sess.ID] = sess
	}
	gapByProject := aggregateGap(gap.msgs, func(e stats.MessageEntry) (string, bool) {
		return projectOf[e.SessionID].ProjectID, true
	})

	startMs, endMs := sp.cacheWindowMs()
	merged := make(map[string]stats.ProjectEntry, len(c.Projects))
	for _, entry := range c.Projects {
		merged[entry.ProjectID] = entry
	}
	for projectID, b := range gapByProject {
		entry, hadCache := merged[projectID]
		if !hadCache {
			name := projectID
			for _, sess := range gapSessions {
				if sess.ProjectID == projectID && sess.ProjectName != "" {
					name = sess.ProjectName
					break
				}
			}
			entry = stats.ProjectEntry{SourceID: s.sourceID(), ProjectID: projectID, ProjectName: name}
		}
		entry.Messages += b.messages
		entry.Cost += b.cost
		addTokens(&entry.Tokens, b.tokens)
		gapSessionCount := int64(len(b.sessions))
		if hadCache && entry.Sessions > 0 {
			overlap, err := s.store.distinctSessionOverlap(ctx, s.sourceID(), startMs, endMs, b.sessionIDs(),
				"AND COALESCE(project_id, '') = ?", []any{projectID})
			if err != nil {
				return out, err
			}
			entry.Sessions = entry.Sessions + gapSessionCount - overlap
		} else {
			entry.Sessions += gapSessionCount
		}
		gapStatus, gapProv := b.cost2.result()
		entry.CostStatus, entry.CostProvenance = mergeCost(entry.CostStatus, entry.CostProvenance, gapStatus, gapProv)
		merged[projectID] = entry
	}
	projects := make([]stats.ProjectEntry, 0, len(merged))
	for _, entry := range merged {
		projects = append(projects, entry)
	}
	sort.Slice(projects, func(i, j int) bool {
		if projects[i].Cost != projects[j].Cost {
			return projects[i].Cost > projects[j].Cost
		}
		if projects[i].Messages != projects[j].Messages {
			return projects[i].Messages > projects[j].Messages
		}
		return projects[i].ProjectID < projects[j].ProjectID
	})
	out.Projects = projects
	gapAgg := newBucketAgg()
	for _, entry := range gap.msgs {
		gapAgg.cost2.add(entry)
	}
	gapStatus, gapProv := gapAgg.cost2.result()
	out.CostStatus, out.CostProvenance = mergeCost(c.CostStatus, c.CostProvenance, gapStatus, gapProv)
	return out, nil
}

// mergeDailyDimension merges per (date, dimension) rows. Session counts are
// summed: only the boundary date can over-count, and per-(day,dimension)
// dedup is not worth a query per row (documented over-count).
func mergeDailyDimension(sourceID, dimension, period string, gran stats.Granularity, c stats.DailyDimensionStats, gapRows []stats.DimensionDayStats, gapStatus stats.CostStatus, gapProv *stats.CostProvenance) stats.DailyDimensionStats {
	type rowKey struct{ date, dim string }
	merged := make(map[rowKey]stats.DimensionDayStats, len(c.Days))
	for _, row := range c.Days {
		merged[rowKey{date: row.Date, dim: row.Dimension}] = row
	}
	for _, row := range gapRows {
		key := rowKey{date: row.Date, dim: row.Dimension}
		existing, ok := merged[key]
		if !ok {
			row.SourceID = sourceID
			merged[key] = row
			continue
		}
		existing.Sessions += row.Sessions
		existing.Messages += row.Messages
		existing.Cost += row.Cost
		addTokens(&existing.Tokens, row.Tokens)
		existing.CostStatus, existing.CostProvenance = mergeCost(existing.CostStatus, existing.CostProvenance, row.CostStatus, row.CostProvenance)
		merged[key] = existing
	}
	rows := make([]stats.DimensionDayStats, 0, len(merged))
	for _, row := range merged {
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Date != rows[j].Date {
			return rows[i].Date < rows[j].Date
		}
		if rows[i].Messages != rows[j].Messages {
			return rows[i].Messages > rows[j].Messages
		}
		return rows[i].Dimension < rows[j].Dimension
	})
	status, prov := mergeCost(c.CostStatus, c.CostProvenance, gapStatus, gapProv)
	return stats.DailyDimensionStats{SourceID: sourceID, Days: rows, Dimension: dimension, Period: period, Granularity: gran, CostStatus: status, CostProvenance: prov}
}

// gapDimensionRows builds per (date, dimension) rows from gap messages for
// the model, project, and processing-mode dimensions (tool rows come from the
// live source).
func gapDimensionRows(sourceID, dimension string, gran stats.Granularity, msgs []stats.MessageEntry, projectOf map[string]stats.SessionEntry) []stats.DimensionDayStats {
	keyOf := func(e stats.MessageEntry) (string, bool) {
		if e.Role != "assistant" {
			return "", false
		}
		switch dimension {
		case "model":
			if e.ModelID == "" {
				return "", false
			}
			return e.ModelID, true
		case "project":
			projectID := projectOf[e.SessionID].ProjectID
			if projectID == "" {
				return "", false
			}
			return projectID, true
		case "processing_mode":
			if e.ProcessingMode == "" {
				if sourceID != "codex" {
					return "", false
				}
				return string(stats.ProcessingModeUnknown), true
			}
			return string(e.ProcessingMode), true
		}
		return "", false
	}
	type rowKey struct{ date, dim string }
	buckets := make(map[rowKey]*bucketAgg)
	for _, entry := range msgs {
		dim, ok := keyOf(entry)
		if !ok {
			continue
		}
		key := rowKey{date: stats.BucketKey(entry.TimeCreated, gran), dim: dim}
		b := buckets[key]
		if b == nil {
			b = newBucketAgg()
			buckets[key] = b
		}
		b.add(entry)
	}
	rows := make([]stats.DimensionDayStats, 0, len(buckets))
	for key, b := range buckets {
		row := stats.DimensionDayStats{SourceID: sourceID, Date: key.date, Dimension: key.dim, Sessions: int64(len(b.sessions)), Messages: b.messages, Cost: b.cost, Tokens: b.tokens}
		row.CostStatus, row.CostProvenance = b.cost2.result()
		rows = append(rows, row)
	}
	return rows
}
