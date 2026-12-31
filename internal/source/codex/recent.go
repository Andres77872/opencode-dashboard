package codex

import (
	"context"
	"sort"

	"opencode-dashboard/internal/source"
)

// recentSnapshot resolves the usual parent links from file heads. If any
// later session_meta adds another dependency or a session spans components,
// resolveParents replays the full bounded set in its original order.
func (s *Source) recentSnapshot(ctx context.Context, files []transcriptFile, disc discoveryResult, generation uint64) (*snapshot, error) {
	byID := make(map[string][]transcriptFile)
	for _, f := range disc.files {
		if f.SessionID != "" {
			byID[f.SessionID] = append(byID[f.SessionID], f)
		}
	}
	queue := append([]transcriptFile(nil), files...)
	metas := make(map[string]fileThreadMeta)
	selected := make([]transcriptFile, 0, len(queue))
	for i := 0; i < len(queue); i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		f := queue[i]
		if _, seen := metas[f.Path]; seen {
			continue
		}
		key := source.FileUnit([]transcriptFile{f}, transcriptStat).Signature
		meta, ok := s.headers.Get(key, "", generation)
		if !ok {
			meta, ok = readThreadMeta(ctx, f)
			if ok {
				s.headers.Put(key, "", generation, meta, 512)
			}
		}
		metas[f.Path] = meta
		selected = append(selected, f)
		queue = append(queue, byID[meta.forkedFromID]...)
		if meta.threadID != meta.sessionID {
			queue = append(queue, byID[meta.sessionID]...)
		}
	}
	groups := source.Connected(selected, func(f transcriptFile) []string {
		m := metas[f.Path]
		return []string{f.SessionID, m.threadID, m.sessionID, m.forkedFromID, m.parentID}
	})
	pricing := s.loadPricing(ctx)
	diag := disc.diagnostics
	result := normalizeRecords(s.opts.CodexHome, nil, pricing, diag)
	for _, group := range groups {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		unit := source.FileUnit(group, transcriptStat)
		// A previously absent parent might have appeared since the last load.
		key := unit.Signature
		part, ok := s.recent.Get(key, pricing.ID, generation)
		if !ok {
			groupDiag := source.SourceDiagnostics{Status: "ok", ScannedFiles: int64(len(group))}
			plain := s.opts.Journal != nil
			for _, file := range group {
				if isCompressedRollout(file.Path) {
					plain = false
					break
				}
			}
			var wanted map[string]bool
			if plain {
				var err error
				part, wanted, err = s.journalSnapshot(ctx, group, groupDiag, pricing, generation)
				if err != nil && ctx.Err() != nil {
					return nil, ctx.Err()
				}
			}
			if part == nil {
				records, d, err := s.parseFileRecords(ctx, group, groupDiag)
				if err != nil {
					return nil, err
				}
				if d.Reason != "" {
					return nil, nil
				}
				wanted = wantedParentThreadIDs(records)
				part = normalizeRecords(s.opts.CodexHome, records, pricing, d)
			}
			for id := range wanted {
				// Only dependencies identified by the header are known to be in
				// the cache key, including when their file is currently absent.
				linked := false
				for _, f := range group {
					m := metas[f.Path]
					if m.forkedFromID == id || (m.sessionID == id && m.threadID != id) {
						linked = true
						break
					}
				}
				if !linked {
					return nil, nil
				}
			}
			// Replay state is private to normalization. Discard raw user text.
			part.seenUserText = nil
			part.seenUsage = nil
			var size int64
			for _, msg := range part.ordered {
				msg.seenAssistant = nil
				msg.seenTools = nil
				size += source.MessageWeight(msg.TextParts, msg.ReasoningParts, msg.ToolParts)
			}
			s.recent.Put(key, pricing.ID, generation, part, size)
		}
		diag.UnsupportedEvents += part.diagnostics.UnsupportedEvents
		diag.MalformedLines += part.diagnostics.MalformedLines
		for id, project := range part.projectMap {
			if prev := result.projectMap[id]; prev != nil && *prev != *project {
				return nil, nil
			}
			result.projectMap[id] = project
		}
		for id, session := range part.sessionMap {
			if result.sessionMap[id] != nil {
				return nil, nil
			}
			result.sessionMap[id] = session
		}
		for id, msg := range part.messageMap {
			if result.messageMap[id] != nil {
				return nil, nil
			}
			result.messageMap[id] = msg
		}
		result.ordered = append(result.ordered, part.ordered...)
	}
	sort.SliceStable(result.ordered, func(i, j int) bool {
		a, b := result.ordered[i].Entry, result.ordered[j].Entry
		if a.TimeCreated.Equal(b.TimeCreated) {
			return a.ID < b.ID
		}
		return a.TimeCreated.Before(b.TimeCreated)
	})
	result.diagnostics = finalizeDiagnostics(diag)
	return result, nil
}
