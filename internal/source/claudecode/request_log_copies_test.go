package claudecode

import (
	"strings"
	"testing"
	"time"

	"opencode-dashboard/internal/stats"
)

// TestParserDropsRequestLogMessageCopies pins which records speak for the
// conversation: a typed record that merely wraps a role-bearing message is a
// copy, while untyped and role-typed records keep their role.
func TestParserDropsRequestLogMessageCopies(t *testing.T) {
	file := transcriptFile{Path: "synthetic-request-log.jsonl", ProjectID: "-redacted-safe", SessionID: "fallback-session"}
	tests := []struct {
		name     string
		line     string
		wantOK   bool
		wantRole string
	}{
		{
			name: "assistant payload copy",
			line: `{"type":"api-request-blob","sessionId":"s","agentId":"a1","hash":"h1","message":{"role":"assistant","content":[{"type":"thinking","thinking":"Copied reasoning.","signature":"sig"}]}}`,
		},
		{
			name: "user payload copy",
			line: `{"type":"api-request-blob","sessionId":"s","hash":"h2","message":{"role":"user","content":[{"type":"text","text":"Copied prompt."}]}}`,
		},
		{
			name: "system payload copy",
			line: `{"type":"api-request-blob","sessionId":"s","hash":"h3","message":{"role":"system","content":[{"type":"text","text":"Copied system prompt."}]}}`,
		},
		{
			name: "copy under a type this parser has never seen",
			line: `{"type":"future-request-copy","sessionId":"s","message":{"role":"assistant","content":"Copied reply."}}`,
		},
		{
			name:     "assistant message",
			line:     `{"type":"assistant","uuid":"a","message":{"role":"assistant","content":"Real reply."}}`,
			wantOK:   true,
			wantRole: "assistant",
		},
		{
			name:     "user message",
			line:     `{"type":"user","uuid":"u","message":{"role":"user","content":"Real prompt."}}`,
			wantOK:   true,
			wantRole: "user",
		},
		{
			name:     "untyped record with a nested role",
			line:     `{"uuid":"n","message":{"role":"assistant","content":"Untyped reply."}}`,
			wantOK:   true,
			wantRole: "assistant",
		},
		{
			name:     "untyped record with a top-level role",
			line:     `{"uuid":"t","role":"user","content":"Untyped prompt."}`,
			wantOK:   true,
			wantRole: "user",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			record, ok, malformed := parseLine(file, 1, tt.line)
			if malformed {
				t.Fatalf("parseLine reported malformed JSON for a well-formed record")
			}
			if ok != tt.wantOK {
				t.Fatalf("parseLine ok = %v, want %v (role %q)", ok, tt.wantOK, record.Role)
			}
			if ok && record.Role != tt.wantRole {
				t.Errorf("Role = %q, want %q", record.Role, tt.wantRole)
			}
		})
	}
}

// TestRequestLogMessageCopiesAreNotCountedAsRequests reproduces a transcript
// from a Claude Code version that logs each outbound request's payload next to
// the conversation. The copies carry no usage, so counting them reported most
// of a session's requests as having lost their usage.
func TestRequestLogMessageCopiesAreNotCountedAsRequests(t *testing.T) {
	src := newTempRegressionSource(t, map[string][]string{
		"-home-andres-projects-grouping/request-log-session.jsonl": requestLogCopyLines(),
	})
	ctx := testContext(t)
	period := stats.PeriodQuery{Period: "all"}

	overview, err := src.Overview(ctx, period)
	if err != nil {
		t.Fatalf("Overview(all) failed: %v", err)
	}
	if overview.Messages != 3 {
		t.Errorf("Overview().Messages = %d, want 3 (1 prompt + 2 API requests); payload copies are not messages", overview.Messages)
	}
	if overview.Requests != 2 {
		t.Errorf("Overview().Requests = %d, want 2; payload copies are not API requests", overview.Requests)
	}
	if overview.Tokens.Input != 400 || overview.Tokens.Output != 60 {
		t.Errorf("Overview().Tokens input/output = %d/%d, want 400/60 from the two real requests", overview.Tokens.Input, overview.Tokens.Output)
	}

	messages, err := src.Messages(ctx, period, 1, 100, chronologicalMessageSort())
	if err != nil {
		t.Fatalf("Messages(all) failed: %v", err)
	}
	if messages.Total != 3 {
		t.Errorf("Messages().Total = %d, want 3", messages.Total)
	}
	for _, msg := range messages.Messages {
		if strings.Contains(msg.ID, ":line-") {
			t.Errorf("Messages() contains %q; only a payload copy lacks a uuid in this transcript", msg.ID)
		}
		if msg.Role != "assistant" {
			continue
		}
		if msg.UsageStatus != stats.UsageStatusRecorded {
			t.Errorf("message %q UsageStatus = %q, want %q; every real request here persisted its usage", msg.ID, msg.UsageStatus, stats.UsageStatusRecorded)
		}
		if msg.ModelID == "" {
			t.Errorf("message %q has no model; a payload copy was counted as a request", msg.ID)
		}
	}

	// The copied tool result must not pair the tool a second time, with the
	// copy's content and the file's modification time.
	toolRequest := mustMessageDetail(t, src, "claude_code:request-log-session:copy-assistant-tool")
	assertDetailToolCompleted(t, toolRequest, "toolu_copy_read", "read completed")

	session, err := src.SessionByID(ctx, "request-log-session")
	if err != nil {
		t.Fatalf("SessionByID(request-log-session) failed: %v", err)
	}
	if session == nil {
		t.Fatalf("SessionByID(request-log-session) = nil, want session detail")
	}
	if session.MessageCount != 3 {
		t.Errorf("SessionByID().MessageCount = %d, want 3", session.MessageCount)
	}
	// A copy has no timestamp of its own, so counting one dates the session at
	// the transcript's modification time instead of its last real record.
	wantUpdated := time.Date(2026, 3, 6, 10, 0, 3, 0, time.UTC)
	if !session.TimeUpdated.Equal(wantUpdated) {
		t.Errorf("SessionByID().TimeUpdated = %s, want %s from the last real record", session.TimeUpdated.UTC().Format(time.RFC3339), wantUpdated.Format(time.RFC3339))
	}
}

func requestLogCopyLines() []string {
	return []string{
		`{"type":"user","uuid":"copy-user-1","session_id":"request-log-session","timestamp":"2026-03-06T10:00:00Z","cwd":"/home/andres/projects/grouping","message":{"role":"user","content":"Read the file and summarize it."}}`,
		`{"type":"api-request-blob","sessionId":"request-log-session","hash":"hash-system","message":{"role":"system","content":[{"type":"text","text":"System prompt copy."}]}}`,
		`{"type":"api-request-blob","sessionId":"request-log-session","hash":"hash-prompt","message":{"role":"user","content":[{"type":"text","text":"Read the file and summarize it."}]}}`,
		`{"type":"api-request","sessionId":"request-log-session","id":"api-request-1","timestamp":"2026-03-06T10:00:00.500Z","params":{"model":"claude-test-computed"}}`,
		`{"type":"assistant","uuid":"copy-assistant-tool","session_id":"request-log-session","timestamp":"2026-03-06T10:00:01Z","cwd":"/home/andres/projects/grouping","message":{"role":"assistant","model":"claude-test-computed","content":[{"type":"tool_use","id":"toolu_copy_read","name":"Read","input":{"file_path":"README.md"}}],"usage":{"input_tokens":100,"output_tokens":20}}}`,
		`{"type":"user","uuid":"copy-tool-result","session_id":"request-log-session","timestamp":"2026-03-06T10:00:02Z","cwd":"/home/andres/projects/grouping","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_copy_read","content":"read completed","is_error":false}]}}`,
		`{"type":"api-request-blob","sessionId":"request-log-session","hash":"hash-assistant","message":{"role":"assistant","content":[{"type":"thinking","thinking":"Copied reasoning.","signature":"sig"},{"type":"tool_use","id":"toolu_copy_read","name":"Read","input":{"file_path":"README.md"}}]}}`,
		`{"type":"api-request-blob","sessionId":"request-log-session","hash":"hash-tool-result","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_copy_read","content":"copied tool output","is_error":false}]}}`,
		`{"type":"api-request","sessionId":"request-log-session","id":"api-request-2","timestamp":"2026-03-06T10:00:02.500Z","params":{"model":"claude-test-computed"}}`,
		`{"type":"assistant","uuid":"copy-assistant-final","session_id":"request-log-session","timestamp":"2026-03-06T10:00:03Z","cwd":"/home/andres/projects/grouping","message":{"role":"assistant","model":"claude-test-computed","content":[{"type":"text","text":"Summary is ready."}],"usage":{"input_tokens":300,"output_tokens":40}}}`,
	}
}
