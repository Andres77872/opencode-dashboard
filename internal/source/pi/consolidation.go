package pi

import (
	"context"
	"path/filepath"
	"time"

	"opencode-dashboard/internal/source"
	"opencode-dashboard/internal/stats"
)

var _ source.ConsolidationSource = (*Source)(nil)

// ConsolidationData exports cache-safe aggregate metadata from one pinned
// snapshot. Raw prompt text, session titles derived from prompts, reasoning
// blocks, and tool payloads never cross this boundary.
func (s *Source) ConsolidationData(ctx context.Context, pq stats.PeriodQuery) (source.ConsolidationData, error) {
	if err := ctx.Err(); err != nil {
		return source.ConsolidationData{}, err
	}
	snap, err := s.snapshotFor(ctx, pq)
	if err != nil {
		return source.ConsolidationData{}, err
	}
	return snap.consolidationData(ctx, pq)
}

func (s *snapshot) consolidationData(ctx context.Context, pq stats.PeriodQuery) (source.ConsolidationData, error) {
	if err := ctx.Err(); err != nil {
		return source.ConsolidationData{}, err
	}
	window, err := s.window(pq)
	if err != nil {
		return source.ConsolidationData{}, err
	}

	sessions := make([]stats.SessionEntry, 0, len(s.sessionMap))
	for _, session := range s.sessionMap {
		if err := ctx.Err(); err != nil {
			return source.ConsolidationData{}, err
		}
		entry := session.entry()
		// Session titles can come from user prompts; strip them before cache storage.
		entry.Title = ""
		entry.CostProvenance = cloneProvenance(entry.CostProvenance)
		sessions = append(sessions, entry)
	}

	filtered := make([]*messageRecord, 0, len(s.ordered))
	messages := make([]source.ConsolidationMessage, 0, len(s.ordered))
	for _, message := range s.ordered {
		if err := ctx.Err(); err != nil {
			return source.ConsolidationData{}, err
		}
		if !window.all && !inWindow(message.Entry.TimeCreated, window) {
			continue
		}
		filtered = append(filtered, message)
		entry := message.Entry
		entry.SessionTitle = ""
		entry.Tokens = cloneTokens(entry.Tokens)
		entry.CostProvenance = cloneProvenance(entry.CostProvenance)
		tools := make([]source.ConsolidationTool, 0, len(message.ToolParts))
		for _, tool := range message.ToolParts {
			tools = append(tools, source.ConsolidationTool{
				Name:   tool.Tool,
				Status: tool.State.Status,
			})
		}
		messages = append(messages, source.ConsolidationMessage{
			Entry: entry,
			Tools: tools,
		})
	}

	_, _, status, provenance := aggregateCostProvenance(filtered)
	return source.ConsolidationData{
		Sessions:       sessions,
		Messages:       messages,
		CostStatus:     status,
		CostProvenance: provenance,
	}, nil
}

func piFileStat(f sessionFile) (string, int64, time.Time) {
	return f.Path + "\x00" + f.RealPath, f.Size, f.ModTime
}

// A missing ancestor still identifies a common lineage for sibling forks.
func (s *Source) ConsolidationPlan(ctx context.Context, pq stats.PeriodQuery) (source.BatchPlan, error) {
	d := discoverData(ctx, s.opts.PiHome, s.opts.SessionDir)
	if !d.available {
		return source.BatchPlan{}, source.UnavailableSourceError{ID: source.SourcePi, Reason: d.diagnostics.Reason}
	}
	groups := source.Connected(d.files, func(f sessionFile) []string {
		ids := []string{canonicalPathKey(f.Path)}
		if f.RealPath != "" {
			ids = append(ids, canonicalPathKey(f.RealPath))
		}
		if h, ok := readHeaderOnly(f.Path); ok {
			if h.ID != "" {
				ids = append(ids, "session:"+h.ID)
			}
			if h.ParentSession != "" {
				ids = append(ids, canonicalPathKey(h.ParentSession))
				if real, err := filepath.EvalSymlinks(h.ParentSession); err == nil {
					ids = append(ids, canonicalPathKey(real))
				}
			}
		}
		return ids
	})
	if err := ctx.Err(); err != nil {
		return source.BatchPlan{}, err
	}
	plan := source.FilePlan(groups, piFileStat, func(ctx context.Context, files []sessionFile) (source.ConsolidationData, []string, error) {
		snap, err := s.parseData(ctx, d.sessionDir, files, d.warnings, d.diagnostics)
		if err != nil {
			return source.ConsolidationData{}, nil, err
		}
		ids := make([]string, 0, len(snap.sessionMap))
		for id := range snap.sessionMap {
			ids = append(ids, id)
		}
		data, err := snap.consolidationData(ctx, pq)
		data.Diagnostics = snap.diagnostics
		return data, ids, err
	})
	plan.Published = func(diag source.SourceDiagnostics) { s.setLastDiagnostics(diag, d.warnings, true) }
	return plan, nil
}
