package claudecode

import (
	"context"
	"sort"

	"opencode-dashboard/internal/source"
)

// Revalidate the whole session family after the bounded TTL, so a newly
// appended tool result can complete an older call. Never derive a grouping
// from file names alone if records carry a different logical session id.
func (s *Source) recentSnapshot(ctx context.Context, files []transcriptFile, diag source.SourceDiagnostics, generation uint64) (*snapshot, error) {
	base := diag
	pricing := s.loadPricing(ctx)
	groups := source.Connected(files, func(file transcriptFile) []string { return []string{file.SessionID} })
	result := normalizeRecords(s.opts.ClaudeHome, nil, pricing, diag)
	for _, group := range groups {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		unit := source.FileUnit(group, transcriptStat)
		part, ok := s.recent.Get(unit.Signature, pricing.ID, generation)
		if !ok {
			groupDiag := source.SourceDiagnostics{Status: "ok", ScannedFiles: int64(len(group))}
			var err error
			if s.opts.Journal != nil {
				part, _ = s.journalSnapshot(ctx, group, groupDiag, pricing, generation)
			}
			// If a file changed during a positional lookup, repeat the normal
			// provider scan. Its diagnostics remain authoritative.
			if part == nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				part, err = s.parsePriced(ctx, group, groupDiag, pricing)
				if err != nil {
					return nil, err
				}
			}
			if part.unshareable {
				return s.parsePriced(ctx, files, base, pricing)
			}
			// Bound retained data by the size of normalized display records. The
			// raw JSONL can be orders of magnitude larger than the redacted view.
			var size int64
			for _, m := range part.ordered {
				size += source.MessageWeight(m.TextParts, m.ReasoningParts, m.ToolParts)
			}
			s.recent.Put(unit.Signature, pricing.ID, generation, part, size)
		}
		diag.MalformedLines += part.diagnostics.MalformedLines
		diag.UnsupportedEvents += part.diagnostics.UnsupportedEvents
		for id, project := range part.projectMap {
			if prev := result.projectMap[id]; prev != nil && *prev != *project {
				return s.parsePriced(ctx, files, base, pricing)
			}
			result.projectMap[id] = project
		}
		for id, session := range part.sessionMap {
			result.sessionMap[id] = session
		}
		result.ordered = append(result.ordered, part.ordered...)
	}
	sort.SliceStable(result.ordered, func(i, j int) bool {
		a, b := result.ordered[i], result.ordered[j]
		return recordLess(a.sortTime, a.sortPath, a.line, b.sortTime, b.sortPath, b.line)
	})
	for _, msg := range result.ordered {
		result.messageMap[msg.Entry.ID] = msg
	}
	result.diagnostics = finalizeDiagnostics(diag)
	return result, nil
}
