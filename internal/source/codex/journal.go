package codex

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"

	"opencode-dashboard/internal/source"
	"opencode-dashboard/internal/stats"
)

// Only the accounting projection is persisted. The original event and
// response types contain free-form text, tool arguments and results.
type journalRecord struct {
	Ref                                        source.LineRef
	Semantic                                   string
	Directory                                  [32]byte
	Timestamp                                  time.Time
	Type, Kind, Turn, Model, Provider          string
	ID, Session, Fork, Parent                  string
	Tier, Call, Tool, Status, Role             string
	Agent, Failed, HasLast, HasTotal, HasTitle bool
	Last, Total                                tokenSnapshot
	UserKey                                    [32]byte
}

func projectRecordForJournal(rec codexRecord, ref source.LineRef) journalRecord {
	// Bind the logical session later, as the first session_meta may
	// arrive after earlier records in the same file.
	r := journalRecord{Ref: ref, Semantic: stableRecordDedupeKey(rec, "metadata"), Type: rec.TopType, Timestamp: rec.Timestamp}
	var dir string
	switch {
	case rec.SessionMeta != nil:
		m := rec.SessionMeta
		r.ID, r.Session, r.Fork, r.Parent = m.ID, m.SessionID, m.ForkedFromID, m.ParentThreadID
		r.Agent, r.Provider, dir = m.AgentRole != "", m.ModelProvider, m.CWD
	case rec.TurnContext != nil:
		c := rec.TurnContext
		r.Turn, r.Model, r.Provider, dir = c.TurnID, c.Model, c.Provider, c.CWD
	case rec.Event != nil:
		e := rec.Event
		r.Kind, r.Turn, r.Tier, r.Call, r.Status = e.PayloadType, e.TurnID, e.ServiceTier, e.CallID, e.Status
		r.HasLast, r.HasTotal, r.Last, r.Total = e.HasLastUsage, e.HasTotalUsage, e.LastUsage, e.TotalUsage
		if e.PayloadType == "user_message" && e.Text != "" {
			r.UserKey = sha256.Sum256([]byte(e.Text))
			r.HasTitle = strings.TrimSpace(e.Text) != ""
		}
	case rec.Response != nil:
		v := rec.Response
		r.Kind, r.Turn, r.Role, r.Tool, r.Call, r.Status, r.Failed = v.ItemType, v.TurnID, v.Role, v.ToolName, v.CallID, v.Status, v.IsError
		r.HasTitle = v.ItemType == "message" && v.Role == "assistant" && strings.TrimSpace(v.Text) != ""
	}
	if dir != "" {
		r.Directory = sha256.Sum256([]byte(dir))
	}
	return r
}

func readJournalLine(file transcriptFile, ref source.LineRef) (codexRecord, error) {
	line, err := ref.Read(file.Path)
	if err != nil {
		return codexRecord{}, err
	}
	rec, ok, _ := parseLine(file, ref.Number, line)
	if !ok {
		return codexRecord{}, errors.New("Codex rollout changed during lookup")
	}
	return rec, nil
}

func (s *Source) journalSnapshot(ctx context.Context, files []transcriptFile, diag source.SourceDiagnostics, pricing pricingSnapshot, generation uint64) (*snapshot, map[string]bool, error) {
	var records []codexRecord
	dirs := make(map[[32]byte]string)
	var titleErr error
	for _, file := range files {
		read, err := s.journal.Read(ctx, s.opts.Journal, source.SourceCodex, file.Path, file.Size, file.ModTime, generation,
			func(ref source.LineRef, line string) (journalRecord, bool, bool, bool) {
				rec, ok, bad := parseLine(file, ref.Number, line)
				if !ok {
					return journalRecord{}, false, bad, !bad && !ignoredTopLevelTypes[rec.TopType]
				}
				return projectRecordForJournal(rec, ref), true, false, false
			})
		if err != nil {
			return nil, nil, err
		}
		diag.MalformedLines += read.Malformed
		diag.UnsupportedEvents += read.Unsupported
		for i := range read.Records {
			r := &read.Records[i]
			rec := codexRecord{File: file, Line: r.Ref.Number, semantic: r.Semantic, Timestamp: r.Timestamp, TopType: r.Type}
			var dir string
			if r.Directory != ([32]byte{}) {
				var ok bool
				dir, ok = dirs[r.Directory]
				if !ok {
					original, err := readJournalLine(file, r.Ref)
					if err != nil {
						return nil, nil, err
					}
					if original.SessionMeta != nil {
						dir = original.SessionMeta.CWD
					} else if original.TurnContext != nil {
						dir = original.TurnContext.CWD
					}
					if sha256.Sum256([]byte(dir)) != r.Directory {
						return nil, nil, errors.New("Codex project changed during lookup")
					}
					dirs[r.Directory] = dir
				}
			}
			var readTitle func() string
			if r.HasTitle {
				ref := r.Ref
				readTitle = func() string {
					original, err := readJournalLine(file, ref)
					if err != nil {
						titleErr = err
						return ""
					}
					var text string
					if original.Event != nil {
						text = original.Event.Text
					} else if original.Response != nil {
						text = original.Response.Text
					}
					return redactAndTruncateMessagePart("text", text).Text
				}
			}
			switch r.Type {
			case "session_meta":
				rec.SessionMeta = &sessionMetaRecord{ID: r.ID, SessionID: r.Session, ForkedFromID: r.Fork, ParentThreadID: r.Parent, ModelProvider: r.Provider, CWD: dir}
				if r.Agent {
					rec.SessionMeta.AgentRole = "subagent"
				}
			case "turn_context":
				rec.TurnContext = &turnContextRecord{TurnID: r.Turn, Model: r.Model, Provider: r.Provider, CWD: dir}
			case "event_msg":
				rec.Event = &eventMsgRecord{
					origin:      &journalLine{file: &file, ref: r.Ref, semantic: r.Semantic},
					PayloadType: r.Kind, TurnID: r.Turn, ServiceTier: r.Tier, CallID: r.Call, Status: r.Status,
					HasLastUsage: r.HasLast, HasTotalUsage: r.HasTotal, LastUsage: r.Last, TotalUsage: r.Total,
					readTitle: readTitle,
				}
				if r.UserKey != ([32]byte{}) {
					rec.Event.replayKey = fmt.Sprintf("%x", r.UserKey)
				}
			case "response_item":
				rec.Response = &responseItemRecord{
					origin:   &journalLine{file: &file, ref: r.Ref, semantic: r.Semantic},
					ItemType: r.Kind, TurnID: r.Turn, Role: r.Role, ToolName: r.Tool, CallID: r.Call,
					Status: r.Status, IsError: r.Failed, readTitle: readTitle,
				}
			case "compacted":
				rec.Compacted = true
			}
			records = append(records, rec)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	wanted := wantedParentThreadIDs(records)
	snap := normalizeRecords(s.opts.CodexHome, records, pricing, diag)
	if titleErr != nil {
		return nil, nil, titleErr
	}

	for _, m := range snap.ordered {
		m.readTitle = nil
	}
	return snap, wanted, nil
}

// Locations are in-memory only. Lazy details must describe the same
// request as the list even if more chunks have arrived during its TTL.
type journalLine struct {
	file     *transcriptFile
	ref      source.LineRef
	semantic string
}

func (m *messageRecord) loadDetail(ctx context.Context) *stats.MessageDetail {
	if len(m.pieces) == 0 {
		return m.detail()
	}
	row := &messageRecord{Entry: m.Entry, seenAssistant: map[string]bool{}, seenTools: map[string]bool{}}
	for _, origin := range m.pieces {
		if ctx.Err() != nil {
			return nil
		}
		rec, err := readJournalLine(*origin.file, origin.ref)
		if err != nil || stableRecordDedupeKey(rec, "metadata") != origin.semantic {
			return nil
		}
		switch {
		case rec.Response != nil:
			row.appendResponsePart(rec.Response, recordTimestamp(rec))
		case rec.Event != nil && rec.Event.PayloadType == "user_message":
			if rec.Event.Text != "" {
				row.TextParts = append(row.TextParts, redactAndTruncateMessagePart("text", rec.Event.Text))
			}
		case rec.Event != nil:
			row.applyToolStatus(rec.Event.CallID, rec.Event.Status, recordTimestamp(rec))
		}
	}
	return row.detail()
}
