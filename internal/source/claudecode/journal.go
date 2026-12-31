package claudecode

import (
	"context"
	"crypto/sha256"
	"errors"
	"time"

	"opencode-dashboard/internal/source"
	"opencode-dashboard/internal/stats"
)

// This is the disk allowlist. Keep the semantic key computed over the complete
// event, but only the fields required for replay, usage and tool pairing.
// Neither paths, prompts, tool arguments nor results are serializable here.
type journalRecord struct {
	Ref                                source.LineRef
	Semantic                           string
	Directory                          [32]byte
	Session, UUID, Request, APIMessage string
	Role, Agent, Model                 string
	Meta, Sidechain                    bool
	Timestamp                          time.Time
	Usage                              tokenUsage
	HasUsage, Complete, Cumulative     bool
	Reported                           float64
	HasReported                        bool
	Text, Reasoning                    bool
	Calls                              []journalCall
	Results                            []journalResult
}

type journalCall struct{ ID, Name string }
type journalResult struct {
	ID     string
	Failed bool
}

func projectRecordForJournal(rec parsedRecord, ref source.LineRef) journalRecord {
	r := journalRecord{
		Ref: ref, Semantic: recordSemanticFingerprint(recordSessionID(rec), rec),
		Session: rec.SessionID, UUID: rec.UUID, Request: rec.RequestID, APIMessage: rec.APIMessageID,
		Role: rec.Role, Agent: rec.Agent, Model: rec.Model, Meta: rec.IsMeta, Sidechain: rec.IsSidechain,
		Timestamp: rec.Timestamp, Usage: rec.Usage, HasUsage: rec.HasUsage, Complete: rec.UsageComplete,
		Cumulative: rec.ReportedUSDCumulative,
		Text:       len(rec.TextParts) > 0, Reasoning: len(rec.ReasoningParts) > 0,
	}
	if rec.ReportedUSD != nil {
		r.HasReported = true
		r.Reported = *rec.ReportedUSD
	}
	if rec.CWD != "" {
		r.Directory = sha256.Sum256([]byte(rec.CWD))
	}
	for _, c := range rec.ToolUses {
		r.Calls = append(r.Calls, journalCall{c.ID, c.Name})
	}
	for _, v := range rec.ToolResults {
		r.Results = append(r.Results, journalResult{v.ToolUseID, v.IsError})
	}
	return r
}

func readJournalLine(file transcriptFile, ref source.LineRef) (parsedRecord, error) {
	line, err := ref.Read(file.Path)
	if err != nil {
		return parsedRecord{}, err
	}
	rec, ok, _ := parseLine(file, ref.Number, line)
	if !ok {
		return parsedRecord{}, errors.New("Claude transcript changed during lookup")
	}
	return rec, nil
}

func (s *Source) journalSnapshot(ctx context.Context, files []transcriptFile, diag source.SourceDiagnostics, pricing pricingSnapshot, generation uint64) (*snapshot, error) {
	var records []parsedRecord
	dirs := make(map[[32]byte]string)
	var titleErr error
	for _, file := range files {
		read, err := s.journal.Read(ctx, s.opts.Journal, source.SourceClaudeCode, file.Path, file.Size, file.ModTime, generation,
			func(ref source.LineRef, line string) (journalRecord, bool, bool, bool) {
				rec, ok, bad := parseLine(file, ref.Number, line)
				if !ok {
					return journalRecord{}, false, bad, !bad
				}
				return projectRecordForJournal(rec, ref), true, false, false
			})
		if err != nil {
			return nil, err
		}
		diag.MalformedLines += read.Malformed
		diag.UnsupportedEvents += read.Unsupported
		for i := range read.Records {
			r := &read.Records[i]
			rec := parsedRecord{origin: &journalLine{file: &file, ref: r.Ref, semantic: r.Semantic}, File: file, Line: r.Ref.Number, semantic: r.Semantic, SessionID: r.Session, UUID: r.UUID,
				RequestID: r.Request, APIMessageID: r.APIMessage, Role: r.Role, Agent: r.Agent, Model: r.Model, IsMeta: r.Meta, IsSidechain: r.Sidechain,
				Timestamp: r.Timestamp, Usage: r.Usage, HasUsage: r.HasUsage, UsageComplete: r.Complete, ReportedUSDCumulative: r.Cumulative}
			if r.HasReported {
				rec.ReportedUSD = &r.Reported
			}
			if r.Directory != ([32]byte{}) {
				dir, ok := dirs[r.Directory]
				if !ok {
					original, err := readJournalLine(file, r.Ref)
					if err != nil {
						return nil, err
					}
					if sha256.Sum256([]byte(original.CWD)) != r.Directory {
						return nil, errors.New("Claude project changed during lookup")
					}
					dir = original.CWD
					dirs[r.Directory] = dir
				}
				rec.CWD = dir
			}
			if r.Text {
				// Preserve text presence and defer the first prompt lookup until
				// after sorting, duplicate removal and streaming-request merging.
				rec.TextParts = []string{""}
				ref := r.Ref
				rec.readTitle = func() string {
					original, err := readJournalLine(file, ref)
					if err != nil || len(original.TextParts) == 0 {
						titleErr = errors.New("Claude title unavailable")
						return ""
					}
					text, _ := truncateText(original.TextParts[0], messageTextMaxBytes)
					return text
				}
			} else if r.Reasoning {
				rec.ReasoningParts = []string{""}
			}
			for _, c := range r.Calls {
				rec.ToolUses = append(rec.ToolUses, parsedToolUse{ID: c.ID, Name: c.Name})
			}
			for idx, v := range r.Results {
				rec.ToolResults = append(rec.ToolResults, parsedToolResult{origin: rec.origin, originIndex: idx, ToolUseID: v.ID, IsError: v.Failed})
			}
			records = append(records, rec)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	snap := normalizeRecords(s.opts.ClaudeHome, records, pricing, diag)
	if titleErr != nil {
		return nil, titleErr
	}

	for _, msg := range snap.ordered {
		msg.readTitle = nil
	}
	for i := range records {
		if recordSessionID(records[i]) != records[i].File.SessionID {
			snap.unshareable = true
			break
		}
	}
	return snap, nil
}

// Locations are in-memory only. Lazy details must describe the same
// request as the list even if more chunks have arrived during its TTL.
type journalLine struct {
	file     *transcriptFile
	ref      source.LineRef
	semantic string
}

type journalPiece struct {
	line        *journalLine
	isResult    bool
	index, tool int
}

func (m *messageRecord) loadDetail(ctx context.Context) *stats.MessageDetail {
	if len(m.pieces) == 0 {
		return m.detail()
	}
	row := &messageRecord{Entry: m.Entry}
	snap := snapshot{messageMap: map[string]*messageRecord{m.Entry.ID: row}}
	pending := make(map[string]pendingToolRef)
	for _, piece := range m.pieces {
		if ctx.Err() != nil {
			return nil
		}
		origin := piece.line
		rec, err := readJournalLine(*origin.file, origin.ref)
		if err != nil || recordSemanticFingerprint(recordSessionID(rec), rec) != origin.semantic {
			return nil
		}
		if piece.isResult {
			if piece.index >= len(rec.ToolResults) {
				return nil
			}
			snap.applyToolResult(pendingToolRef{MessageID: m.Entry.ID, Index: piece.tool}, rec.ToolResults[piece.index], recordTimestamp(rec))
		} else if m.Entry.Role == "user" {
			row.appendTextParts(rec.TextParts)
			row.appendReasoningParts(rec.ReasoningParts)
		} else {
			snap.appendAssistantContent(row, m.Entry.SessionID, rec, recordTimestamp(rec), pending)
		}
	}
	return row.detail()
}
