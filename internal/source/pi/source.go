// Package pi passively reads Pi coding-agent local JSONL session transcripts.
// It is strictly read-only, local-only, performs zero network requests, and
// never opens or reuses auth.json or any provider credentials.
package pi

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"time"

	"opencode-dashboard/internal/config"
	"opencode-dashboard/internal/source"
	"opencode-dashboard/internal/stats"
)

const (
	piSourceID           = string(source.SourcePi)
	piDataLayout         = "pi-jsonl-tree-v3"
	defaultSnapshotTTL   = 15 * time.Second
	defaultSourceTimeout = 10 * time.Second
	boundedLoadMargin    = 10 * time.Minute
)

type Options struct {
	PiHome              string
	PathSource          string
	SessionDir          string
	PricingSnapshotPath string
	PricingAliases      source.PricingAliasResolver
	PricingRates        source.PricingRateIndex
	SnapshotTTL         time.Duration
	ScanTimeout         time.Duration
}

// Source passively reads Pi's local session transcripts and redacted non-auth
// configuration files. It never writes to the Pi agent directory and never
// accesses auth.json or external services.
type Source struct {
	fullLoad    source.LoadGate
	boundedLoad source.LoadGate
	recent      source.Recent[*snapshot]
	opts        Options

	mu             sync.Mutex
	generation     uint64
	snapshot       *snapshot
	loadedAt       time.Time
	lastDiag       source.SourceDiagnostics
	lastWarnings   []string
	lastStatus     bool
	pricing        pricingSnapshot
	pricingErr     error
	pricingAliases source.PricingAliasResolver
	pricingRates   source.PricingRateIndex

	bounded         *snapshot
	boundedFrom     time.Time
	boundedLoadedAt time.Time
}

var (
	_ source.Source                   = (*Source)(nil)
	_ source.ConsolidationSource      = (*Source)(nil)
	_ source.PricingCatalogSource     = (*Source)(nil)
	_ source.BasePricingCatalogSource = (*Source)(nil)
	_ source.PricingInvalidator       = (*Source)(nil)
)

func New(opts Options) *Source {
	if opts.PiHome == "" {
		opts.PiHome = defaultPiHome()
	}
	if opts.PathSource == "" {
		opts.PathSource = "$HOME/.pi/agent"
	}
	if opts.SnapshotTTL <= 0 {
		opts.SnapshotTTL = defaultSnapshotTTL
	}
	if opts.ScanTimeout <= 0 {
		opts.ScanTimeout = defaultSourceTimeout
	}
	return &Source{
		opts:           opts,
		pricingAliases: opts.PricingAliases,
		pricingRates:   opts.PricingRates,
	}
}

func defaultPiHome() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(".", ".pi", "agent")
	}
	return filepath.Join(home, ".pi", "agent")
}

// SessionDir returns the resolved Pi session storage directory for cache
// fingerprinting and discovery parity.
func (s *Source) SessionDir() string {
	if s == nil {
		return ""
	}
	return config.ResolvePiSessionDir(s.opts.PiHome, s.opts.SessionDir).Path
}

func (s *Source) Info(ctx context.Context) source.SourceInfo {
	if s == nil {
		return unavailableInfo("", "", "Pi source is not configured")
	}
	diag, extraWarnings, available := s.currentDiagnostics(ctx)
	warnings := []string{
		"Pi session transcripts are plaintext local files and may contain sensitive content",
		"Pi support is passive, local-only, read-only, and never accesses auth.json or external services",
	}
	warnings = append(warnings, extraWarnings...)
	return source.SourceInfo{
		ID:           source.SourcePi,
		Label:        "Pi",
		Kind:         "jsonl",
		Available:    available,
		Path:         s.opts.PiHome,
		PathSource:   s.opts.PathSource,
		ReadOnly:     true,
		LocalOnly:    true,
		DataLayout:   piDataLayout,
		Capabilities: []string{"overview", "daily", "models", "tools", "projects", "sessions", "messages", "config"},
		Warnings:     warnings,
		Diagnostics:  diag,
		CostPolicy: source.CostPolicy{
			Status:            string(stats.CostMixed),
			Currency:          "USD",
			PricingSnapshotID: s.pricingSnapshotID(ctx),
			Note:              piCostPolicyNote,
		},
		Privacy: source.PrivacyInfo{
			PlaintextTranscripts: true,
			ReadOnly:             true,
			LocalOnly:            true,
			Redaction:            true,
			Warnings: []string{
				"Local Pi session transcripts can contain prompts, reasoning, tool input/output, paths, patches, images, and secrets",
			},
		},
	}
}

func unavailableInfo(path, pathSource, reason string) source.SourceInfo {
	return source.SourceInfo{
		ID:          source.SourcePi,
		Label:       "Pi",
		Kind:        "jsonl",
		Available:   false,
		Path:        path,
		PathSource:  pathSource,
		ReadOnly:    true,
		LocalOnly:   true,
		DataLayout:  piDataLayout,
		Warnings:    []string{"Pi session transcripts are plaintext local files and may contain sensitive content"},
		Diagnostics: source.SourceDiagnostics{Status: "unavailable", Reason: reason},
		CostPolicy:  source.CostPolicy{Status: string(stats.CostMissing), Currency: "USD", Note: "Pi source is unavailable"},
		Privacy:     source.PrivacyInfo{PlaintextTranscripts: true, ReadOnly: true, LocalOnly: true, Redaction: true},
	}
}

func (s *Source) Overview(ctx context.Context, pq stats.PeriodQuery) (stats.OverviewStats, error) {
	snap, err := s.snapshotFor(ctx, pq)
	if err != nil {
		return stats.OverviewStats{}, err
	}
	return snap.overview(pq)
}

func (s *Source) Daily(ctx context.Context, pq stats.PeriodQuery, granularity ...stats.Granularity) (stats.DailyStats, error) {
	snap, err := s.snapshotFor(ctx, pq)
	if err != nil {
		return stats.DailyStats{}, err
	}
	return snap.daily(pq, granularity...)
}

func (s *Source) DailyDimension(ctx context.Context, dimension string, pq stats.PeriodQuery, granularity ...stats.Granularity) (stats.DailyDimensionStats, error) {
	snap, err := s.snapshotFor(ctx, pq)
	if err != nil {
		return stats.DailyDimensionStats{}, err
	}
	return snap.dailyDimension(dimension, pq, granularity...)
}

func (s *Source) Models(ctx context.Context, pq stats.PeriodQuery) (stats.ModelStats, error) {
	snap, err := s.snapshotFor(ctx, pq)
	if err != nil {
		return stats.ModelStats{}, err
	}
	return snap.models(pq)
}

func (s *Source) Tools(ctx context.Context, pq stats.PeriodQuery) (stats.ToolStats, error) {
	snap, err := s.snapshotFor(ctx, pq)
	if err != nil {
		return stats.ToolStats{}, err
	}
	return snap.tools(pq)
}

func (s *Source) Projects(ctx context.Context, pq stats.PeriodQuery) (stats.ProjectStats, error) {
	snap, err := s.snapshotFor(ctx, pq)
	if err != nil {
		return stats.ProjectStats{}, err
	}
	return snap.projects(pq)
}

func (s *Source) ProjectByID(ctx context.Context, id string, pq stats.PeriodQuery, page, limit int) (*stats.ProjectDetail, error) {
	snap, err := s.snapshotFor(ctx, pq)
	if err != nil {
		return nil, err
	}
	return snap.projectByID(id, pq, page, limit)
}

func (s *Source) Sessions(ctx context.Context, query stats.SessionQuery) (stats.SessionList, error) {
	snap, err := s.snapshotFor(ctx, stats.PeriodQuery{FromTime: query.FromTime})
	if err != nil {
		return stats.SessionList{}, err
	}
	return snap.sessions(query)
}

func (s *Source) SessionByID(ctx context.Context, id string) (*stats.SessionDetail, error) {
	snap, err := s.loadSnapshot(ctx)
	if err != nil {
		return nil, err
	}
	return snap.sessionByID(id), nil
}

func (s *Source) Messages(ctx context.Context, pq stats.PeriodQuery, page, limit int, sortSpec stats.MessageSort) (stats.MessageList, error) {
	snap, err := s.snapshotFor(ctx, pq)
	if err != nil {
		return stats.MessageList{}, err
	}
	return snap.messages(pq, page, limit, sortSpec)
}

func (s *Source) MessageByID(ctx context.Context, id string) (*stats.MessageDetail, error) {
	snap, err := s.loadSnapshot(ctx)
	if err != nil {
		return nil, err
	}
	return snap.messageByID(id), nil
}

func (s *Source) Invalidate() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.generation++
	s.recent.Clear()
	s.snapshot = nil
	s.loadedAt = time.Time{}
	s.bounded = nil
	s.boundedFrom = time.Time{}
	s.boundedLoadedAt = time.Time{}
}

func (s *Source) currentDiagnostics(ctx context.Context) (source.SourceDiagnostics, []string, bool) {
	s.mu.Lock()
	if s.snapshot != nil && time.Since(s.loadedAt) <= s.opts.SnapshotTTL {
		diag := s.snapshot.diagnostics
		warnings := append([]string(nil), s.snapshot.warnings...)
		available := diag.Status != "unavailable" && diag.Status != "empty"
		s.mu.Unlock()
		return diag, warnings, available
	}
	lastDiag := s.lastDiag
	lastWarnings := append([]string(nil), s.lastWarnings...)
	lastAvailable := s.lastStatus
	s.mu.Unlock()

	disc := discoverData(ctx, s.opts.PiHome, s.opts.SessionDir)
	if !disc.available {
		if ctx.Err() != nil {
			if lastDiag.Status != "" {
				return lastDiag, lastWarnings, lastAvailable
			}
			return disc.diagnostics, disc.warnings, false
		}
		s.setLastDiagnostics(disc.diagnostics, disc.warnings, false)
		return disc.diagnostics, disc.warnings, false
	}
	if lastDiag.Status != "" && lastAvailable {
		lastDiag.ScannedFiles = disc.diagnostics.ScannedFiles
		return lastDiag, disc.warnings, true
	}
	s.setLastDiagnostics(disc.diagnostics, disc.warnings, true)
	return disc.diagnostics, disc.warnings, true
}

func (s *Source) setLastDiagnostics(diag source.SourceDiagnostics, warnings []string, available bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastDiag = diag
	s.lastWarnings = append([]string(nil), warnings...)
	s.lastStatus = available
}

func (s *Source) snapshotFor(ctx context.Context, pq stats.PeriodQuery) (*snapshot, error) {
	if pq.FromTime.IsZero() {
		return s.loadSnapshot(ctx)
	}
	return s.loadBoundedSnapshot(ctx, pq.FromTime)
}

func (s *Source) loadSnapshot(ctx context.Context) (*snapshot, error) {
	if s == nil {
		return nil, source.UnavailableSourceError{ID: source.SourcePi, Reason: "Pi source is not configured"}
	}
	ctx, cancel := s.contextWithTimeout(ctx)
	defer cancel()
	if err := s.fullLoad.Acquire(ctx); err != nil {
		return nil, err
	}
	defer s.fullLoad.Release()

	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		s.mu.Lock()
		if s.snapshot != nil && time.Since(s.loadedAt) <= s.opts.SnapshotTTL {
			snap := s.snapshot
			s.mu.Unlock()
			return snap, nil
		}
		generation := s.generation
		s.mu.Unlock()

		disc := discoverData(ctx, s.opts.PiHome, s.opts.SessionDir)
		if !disc.available {
			s.mu.Lock()
			if s.generation != generation {
				s.mu.Unlock()
				continue
			}
			if err := ctx.Err(); err != nil {
				s.mu.Unlock()
				return nil, err
			}
			s.lastDiag = disc.diagnostics
			s.lastWarnings = append([]string(nil), disc.warnings...)
			s.lastStatus = false
			s.mu.Unlock()
			return nil, source.UnavailableSourceError{ID: source.SourcePi, Reason: disc.diagnostics.Reason}
		}

		snap, err := s.parseData(ctx, disc.sessionDir, disc.files, disc.warnings, disc.diagnostics)
		if err != nil {
			s.mu.Lock()
			stale := s.generation != generation
			s.mu.Unlock()
			if stale {
				continue
			}
			return nil, err
		}

		s.mu.Lock()
		if s.generation != generation {
			s.mu.Unlock()
			continue
		}
		s.snapshot = snap
		s.loadedAt = time.Now()
		s.lastDiag = snap.diagnostics
		s.lastWarnings = append([]string(nil), snap.warnings...)
		s.lastStatus = snap.diagnostics.Status != "unavailable" && snap.diagnostics.Status != "empty"
		s.mu.Unlock()
		return snap, nil
	}
}

func (s *Source) loadBoundedSnapshot(ctx context.Context, from time.Time) (*snapshot, error) {
	if s == nil {
		return nil, source.UnavailableSourceError{ID: source.SourcePi, Reason: "Pi source is not configured"}
	}
	ctx, cancel := s.contextWithTimeout(ctx)
	defer cancel()
	if err := s.boundedLoad.Acquire(ctx); err != nil {
		return nil, err
	}
	defer s.boundedLoad.Release()
	pruneT := from.UTC().Add(-boundedLoadMargin)

	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		s.mu.Lock()
		if s.snapshot != nil && time.Since(s.loadedAt) <= s.opts.SnapshotTTL {
			snap := s.snapshot
			s.mu.Unlock()
			return snap, nil
		}
		if s.bounded != nil && time.Since(s.boundedLoadedAt) <= s.opts.SnapshotTTL && !s.boundedFrom.After(pruneT) {
			snap := s.bounded
			s.mu.Unlock()
			return snap, nil
		}
		generation := s.generation
		s.mu.Unlock()

		disc := discoverData(ctx, s.opts.PiHome, s.opts.SessionDir)
		if !disc.available {
			s.mu.Lock()
			if s.generation != generation {
				s.mu.Unlock()
				continue
			}
			if err := ctx.Err(); err != nil {
				s.mu.Unlock()
				return nil, err
			}
			s.lastDiag = disc.diagnostics
			s.lastWarnings = append([]string(nil), disc.warnings...)
			s.lastStatus = false
			s.mu.Unlock()
			return nil, source.UnavailableSourceError{ID: source.SourcePi, Reason: disc.diagnostics.Reason}
		}

		selected := selectBoundedWithForkAncestors(ctx, disc.files, pruneT)
		unit := source.FileUnit(selected, piFileStat)
		var statErr error
		pricing := s.loadPricing(ctx).ID
		snap, hit := s.recent.Get(unit.Signature, pricing, generation)
		var err error
		if statErr != nil || !hit {
			snap, err = s.parseData(ctx, disc.sessionDir, selected, disc.warnings, disc.diagnostics)
			if err == nil && statErr == nil && ctx.Err() == nil && snap.diagnostics.Reason == "" {
				s.recent.Put(unit.Signature, pricing, generation, snap, unit.Bytes)
			}
		}
		if err != nil {
			s.mu.Lock()
			stale := s.generation != generation
			s.mu.Unlock()
			if stale {
				continue
			}
			return nil, err
		}

		s.mu.Lock()
		if s.generation != generation {
			s.mu.Unlock()
			continue
		}
		s.bounded = snap
		s.boundedFrom = pruneT
		s.boundedLoadedAt = time.Now()
		s.mu.Unlock()
		return snap, nil
	}
}

// selectBoundedWithForkAncestors keeps files modified at or after pruneT and
// transitively pulls in any pruned parentSession files referenced by kept forks
// so replayed ancestor entries are never miscounted as fresh usage.
func selectBoundedWithForkAncestors(ctx context.Context, all []sessionFile, pruneT time.Time) []sessionFile {
	byPath := make(map[string]sessionFile, len(all)*2)
	for _, f := range all {
		byPath[canonicalPathKey(f.Path)] = f
		if f.RealPath != "" {
			byPath[canonicalPathKey(f.RealPath)] = f
		}
	}

	included := make(map[string]bool)
	queue := make([]sessionFile, 0)
	for _, f := range all {
		if !f.ModTime.Before(pruneT) {
			key := canonicalPathKey(f.Path)
			if !included[key] {
				included[key] = true
				queue = append(queue, f)
			}
		}
	}

	// Transitively follow header.parentSession links on kept files.
	for head := 0; head < len(queue); head++ {
		if ctx.Err() != nil {
			break
		}
		f := queue[head]
		hdr, ok := readHeaderOnly(f.Path)
		if !ok || hdr.ParentSession == "" {
			continue
		}
		parentFile, found := byPath[canonicalPathKey(hdr.ParentSession)]
		if !found {
			if resolved, err := filepath.EvalSymlinks(hdr.ParentSession); err == nil {
				parentFile, found = byPath[canonicalPathKey(resolved)]
			}
		}
		if !found {
			continue
		}
		pKey := canonicalPathKey(parentFile.Path)
		if !included[pKey] {
			included[pKey] = true
			queue = append(queue, parentFile)
		}
	}
	return queue
}

func (s *Source) parseData(ctx context.Context, sessionDir string, files []sessionFile, warnings []string, diag source.SourceDiagnostics) (*snapshot, error) {
	pricing := s.loadPricing(ctx)
	parsed := make([]parsedSession, 0, len(files))
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		session, err := parseSessionFile(ctx, file, &diag)
		if err != nil {
			if os.IsNotExist(err) || os.IsPermission(err) {
				diag.Reason = appendReason(diag.Reason, "a Pi session transcript could not be read")
				continue
			}
			return nil, err
		}
		parsed = append(parsed, session)
	}
	return normalizeSessions(s.opts.PiHome, sessionDir, parsed, pricing, warnings, diag), nil
}

func (s *Source) contextWithTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); hasDeadline {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, s.opts.ScanTimeout)
}
