package pi

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"opencode-dashboard/internal/config"
	"opencode-dashboard/internal/stats"
)

func writePiFixture(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", full, err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", full, err)
		}
	}
	return root
}

func TestPiDiscoveryAndDiagnostics(t *testing.T) {
	t.Setenv(config.EnvPiSessionDir, "")

	t.Run("missing home is unavailable", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "does-not-exist")
		src := New(Options{PiHome: missing, PathSource: "--pi-home"})
		info := src.Info(context.Background())
		if info.Available {
			t.Fatalf("expected unavailable, got %+v", info)
		}
		if info.Diagnostics.Status != "unavailable" || !strings.Contains(info.Diagnostics.Reason, "not found") {
			t.Fatalf("unexpected diagnostics: %+v", info.Diagnostics)
		}
	})

	t.Run("empty sessions dir is empty", func(t *testing.T) {
		home := writePiFixture(t, map[string]string{
			"settings.json": `{"defaultProvider":"openai-codex"}`,
		})
		src := New(Options{PiHome: home, PathSource: "--pi-home"})
		info := src.Info(context.Background())
		if info.Available || info.Diagnostics.Status != "empty" {
			t.Fatalf("expected empty status, got %+v", info)
		}
	})

	t.Run("flat custom session dir and relative settings warning", func(t *testing.T) {
		home := writePiFixture(t, map[string]string{
			"settings.json": `{"sessionDir":"relative-sessions"}`,
			"sessions/--proj--/2026-12-09T10-00-00-000Z_s1.jsonl": strings.Join([]string{
				`{"type":"session","version":3,"id":"s1","timestamp":"2026-12-09T10:00:00.000Z","cwd":"/work/alpha"}`,
				`{"type":"message","id":"u1","parentId":null,"timestamp":"2026-12-09T10:00:01.000Z","message":{"role":"user","content":"hello","timestamp":1796810401000}}`,
			}, "\n") + "\n",
		})
		src := New(Options{PiHome: home, PathSource: "--pi-home"})
		info := src.Info(context.Background())
		if !info.Available || info.Diagnostics.ScannedFiles != 1 {
			t.Fatalf("expected available with 1 file, got %+v", info)
		}
		foundRelWarn := false
		for _, w := range info.Warnings {
			if strings.Contains(w, "relative sessionDir") {
				foundRelWarn = true
			}
		}
		if !foundRelWarn {
			t.Fatalf("expected relative sessionDir warning, got %v", info.Warnings)
		}

		// Custom flat session dir overrides default grouped dir.
		customSessions := writePiFixture(t, map[string]string{
			"2026-12-09T11-00-00-000Z_flat1.jsonl": strings.Join([]string{
				`{"type":"session","version":3,"id":"flat1","timestamp":"2026-12-09T11:00:00.000Z","cwd":"/work/beta"}`,
				`{"type":"message","id":"u1","parentId":null,"timestamp":"2026-12-09T11:00:01.000Z","message":{"role":"user","content":"flat prompt","timestamp":1796814001000}}`,
			}, "\n") + "\n",
		})
		flatSrc := New(Options{PiHome: home, SessionDir: customSessions, PathSource: "--pi-home"})
		if flatSrc.SessionDir() != customSessions {
			t.Fatalf("SessionDir() = %q, want %q", flatSrc.SessionDir(), customSessions)
		}
		sessions, err := flatSrc.Sessions(context.Background(), stats.SessionQuery{Period: "all"})
		if err != nil {
			t.Fatalf("Sessions(flat): %v", err)
		}
		if sessions.Total != 1 || sessions.Sessions[0].ID != "flat1" {
			t.Fatalf("expected flat1 session, got %+v", sessions)
		}
	})
}

func TestPiNormalizationAllFiveUsageSourcesDisjointTokensAndTools(t *testing.T) {
	t.Setenv(config.EnvPiSessionDir, "")
	largeB64 := strings.Repeat("A", 128*1024) // 128 KiB image payload (exceeds bufio.Scanner default 64 KiB)
	sessionJSONL := strings.Join([]string{
		`{"type":"session","version":3,"id":"sess-full","timestamp":"2026-12-09T10:00:00.000Z","cwd":"/work/demo-app"}`,
		// Leading system prompt delta (ignored in totals)
		`{"type":"message","id":"sys1","parentId":null,"timestamp":"2026-12-09T10:00:00.100Z","message":{"role":"system","content":"","sections":{"preamble":"sys"},"timestamp":1796810400100}}`,
		`{"type":"model_change","id":"mc1","parentId":"sys1","timestamp":"2026-12-09T10:00:00.200Z","provider":"openai-codex","modelId":"gpt-6.2-sol"}`,
		`{"type":"thinking_level_change","id":"tl1","parentId":"mc1","timestamp":"2026-12-09T10:00:00.300Z","thinkingLevel":"high"}`,
		// User message with inline base64 image
		`{"type":"message","id":"u1","parentId":"tl1","timestamp":"2026-12-09T10:00:01.000Z","message":{"role":"user","content":[{"type":"text","text":"Inspect repo"},{"type":"image","mimeType":"image/png","data":"` + largeB64 + `"}],"timestamp":1796810401000}}`,
		// Usage source 1: Assistant message (subscription provider openai-codex, reasoning=37 inside output=53, cacheWrite1h subset of cacheWrite)
		`{"type":"message","id":"a1","parentId":"u1","timestamp":"2026-12-09T10:00:02.000Z","message":{"role":"assistant","api":"openai-codex-responses","provider":"openai-codex","model":"gpt-6.2-sol","responseId":"resp_1","thinkingLevel":"high","stopReason":"toolUse","timestamp":1796810402000,"content":[{"type":"thinking","thinking":"Let me inspect files","thinkingSignature":"opaque_sig_secret"},{"type":"toolCall","id":"call_1","name":"read","arguments":{"path":"/secret/dir/file.go"}},{"type":"toolCall","id":"call_2","name":"mcp__docs__search","arguments":{"q":"pi"}}],"usage":{"input":237,"output":53,"cacheRead":2816,"cacheWrite":100,"cacheWrite1h":40,"reasoning":37,"totalTokens":3206,"cost":{"input":0.000474,"output":0.00053,"cacheRead":0.0002816,"cacheWrite":0.00025,"total":0.0015356,"totalFromProvider":false}}}}`,
		// Tool results: call_1 ok with durationMs & nestedCalls; call_2 error; plus nested usage (usage source 5)
		`{"type":"message","id":"tr1","parentId":"a1","timestamp":"2026-12-09T10:00:03.000Z","message":{"role":"toolResult","toolCallId":"call_1","toolName":"read","content":[{"type":"text","text":"package main"}],"isError":false,"durationMs":250,"timestamp":1796810403000,"nestedCalls":{"calls":[{"id":"n1","name":"ls","status":"ok"}],"complete":true},"usage":{"input":100,"output":20,"cacheRead":0,"cacheWrite":0,"totalTokens":120,"cost":{"input":0.0001,"output":0.0002,"cacheRead":0,"cacheWrite":0,"total":0.0003,"totalFromProvider":false}}}}`,
		`{"type":"message","id":"tr2","parentId":"tr1","timestamp":"2026-12-09T10:00:04.000Z","message":{"role":"toolResult","toolCallId":"call_2","toolName":"mcp__docs__search","content":[{"type":"text","text":"timeout"}],"isError":true,"durationMs":500,"timestamp":1796810404000}}`,
		// Direct user bashExecution (must NOT count in Requests, Messages, or Tools)
		`{"type":"message","id":"be1","parentId":"tr2","timestamp":"2026-12-09T10:00:05.000Z","message":{"role":"bashExecution","command":"git status","output":"clean","exitCode":0,"cancelled":false,"truncated":false,"timestamp":1796810405000}}`,
		// Extension custom_message and custom state (ignored in totals)
		`{"type":"custom_message","id":"cm1","parentId":"be1","timestamp":"2026-12-09T10:00:05.500Z","customType":"ext","content":"injected","display":true}`,
		`{"type":"custom","id":"cu1","parentId":"cm1","timestamp":"2026-12-09T10:00:05.600Z","customType":"pi.virtual-model-state","data":{"state":"ok"}}`,
		// Usage source 2: standalone usage entry (cache_warm)
		`{"type":"usage","id":"us1","parentId":"cu1","timestamp":"2026-12-09T10:00:06.000Z","kind":"cache_warm","provider":"anthropic","model":"claude-sonnet-5-5","usage":{"input":0,"output":0,"cacheRead":5000,"cacheWrite":0,"totalTokens":5000,"cost":{"input":0,"output":0,"cacheRead":0.00075,"cacheWrite":0,"total":0.00075,"totalFromProvider":false}}}`,
		// Usage source 3: compaction entry with usage (inherits model from mc1 along parentId chain)
		`{"type":"compaction","id":"cp1","parentId":"us1","timestamp":"2026-12-09T10:00:07.000Z","summary":"Compacted history","firstKeptEntryId":"u1","tokensBefore":4000,"usage":{"input":400,"output":100,"cacheRead":0,"cacheWrite":0,"totalTokens":500,"cost":{"input":0.0008,"output":0.001,"cacheRead":0,"cacheWrite":0,"total":0.0018,"totalFromProvider":false}}}`,
		// In-file /tree branch from u1 + Usage source 4: branch_summary with usage + aborted turn + provider-reported turn
		`{"type":"branch_summary","id":"bs1","parentId":"u1","timestamp":"2026-12-09T10:00:08.000Z","fromId":"cp1","summary":"Explored A","usage":{"input":200,"output":50,"cacheRead":0,"cacheWrite":0,"totalTokens":250,"cost":{"input":0.0004,"output":0.0005,"cacheRead":0,"cacheWrite":0,"total":0.0009,"totalFromProvider":false}}}`,
		// Aborted turn with zero usage -> RequestAccounting unavailable/cancelled
		`{"type":"message","id":"a2","parentId":"bs1","timestamp":"2026-12-09T10:00:09.000Z","message":{"role":"assistant","api":"google-interactions","provider":"google-ai-ultra","model":"gemini-4-neon","stopReason":"aborted","errorMessage":"Operation aborted","durationMs":4841,"timestamp":1796810409000,"content":[{"type":"thinking","thinking":"partial"}],"usage":{"input":0,"output":0,"cacheRead":0,"cacheWrite":0,"totalTokens":0,"cost":{"input":0,"output":0,"cacheRead":0,"cacheWrite":0,"total":0}}}}`,
		// OpenRouter provider-reported turn with responseModel override
		`{"type":"message","id":"a3","parentId":"a2","timestamp":"2026-12-09T10:00:10.000Z","message":{"role":"assistant","api":"openai-completions","provider":"openrouter","model":"anthropic/claude-sonnet-5-5","responseModel":"claude-sonnet-5-5","stopReason":"stop","timestamp":1796810410000,"content":[{"type":"text","text":"All done."}],"usage":{"input":500,"output":100,"cacheRead":0,"cacheWrite":0,"reasoning":0,"totalTokens":600,"cost":{"input":0.0015,"output":0.0015,"cacheRead":0,"cacheWrite":0,"total":0.003,"totalFromProvider":true}}}}`,
		// context_edit omitting a1 from LLM context must NOT change historical usage totals
		`{"type":"context_edit","id":"ce1","parentId":"a3","timestamp":"2026-12-09T10:00:11.000Z","targetId":"a1","replacement":null}`,
		// session_info sets authoritative title
		`{"type":"session_info","id":"si1","parentId":"ce1","timestamp":"2026-12-09T10:00:12.000Z","name":"Refactor monitor catalog"}`,
		// Unknown future entry type -> UnsupportedEvents == 1
		`{"type":"future_event_v99","id":"fu1","parentId":"si1","timestamp":"2026-12-09T10:00:13.000Z"}`,
		// Truncated/malformed trailing line (mid-write) -> MalformedLines == 1
		`{"type":"message","id":"partial`,
	}, "\n") + "\n"

	home := writePiFixture(t, map[string]string{
		"sessions/--work-demo-app--/2026-12-09T10-00-00-000Z_sess-full.jsonl": sessionJSONL,
	})
	src := New(Options{PiHome: home, PathSource: "--pi-home"})
	ctx := context.Background()

	ov, err := src.Overview(ctx, stats.PeriodQuery{Period: "all"})
	if err != nil {
		t.Fatalf("Overview: %v", err)
	}
	if ov.SourceID != "pi" {
		t.Fatalf("SourceID = %q, want pi", ov.SourceID)
	}
	// 1 user + 7 assistant/request rows (a1, tr1.usage, us1, cp1, bs1, a2 aborted, a3)
	if ov.Sessions != 1 || ov.Messages != 8 || ov.Requests != 7 {
		t.Fatalf("Overview counts = sessions:%d messages:%d requests:%d, want 1/8/7", ov.Sessions, ov.Messages, ov.Requests)
	}
	// Verify exact disjoint token sums:
	// Input: 237 + 100 + 0 + 400 + 200 + 0 + 500 = 1437
	// Output (disjoint of reasoning): (53-37)=16 + 20 + 0 + 100 + 50 + 0 + 100 = 286
	// Reasoning: 37
	// CacheRead: 2816 + 5000 = 7816
	// CacheWrite: 100 (cacheWrite1h=40 NOT double-counted)
	if ov.Tokens.Input != 1437 || ov.Tokens.Output != 286 || ov.Tokens.Reasoning != 37 ||
		ov.Tokens.Cache.Read != 7816 || ov.Tokens.Cache.Write != 100 {
		t.Fatalf("Overview tokens = %+v, want in=1437 out=286 reas=37 cr=7816 cw=100", ov.Tokens)
	}
	// Total tokens = 1437 + 286 + 37 + 7816 + 100 = 9676 == 3206 + 120 + 5000 + 500 + 250 + 0 + 600
	if got := tokenSum(ov.Tokens); got != 9676 {
		t.Fatalf("total token sum = %d, want 9676", got)
	}
	// Total cost = 0.0015356 + 0.0003 + 0.00075 + 0.0018 + 0.0009 + 0 + 0.003 = 0.0082856
	if math.Abs(ov.Cost-0.0082856) > 1e-9 {
		t.Fatalf("Overview cost = %.9f, want 0.0082856", ov.Cost)
	}
	if ov.CostStatus != stats.CostMixed {
		t.Fatalf("Overview CostStatus = %q, want mixed", ov.CostStatus)
	}
	if ov.RequestAccounting == nil ||
		ov.RequestAccounting.UsageRecorded != 6 ||
		ov.RequestAccounting.UsageUnavailable != 1 ||
		ov.RequestAccounting.UsageUnavailableReasons.Cancelled != 1 ||
		ov.RequestAccounting.TraceCoverage != stats.TraceCoverageComplete {
		t.Fatalf("RequestAccounting = %+v", ov.RequestAccounting)
	}

	// Diagnostics should record 1 malformed line and 1 unsupported event.
	info := src.Info(ctx)
	if info.Diagnostics.MalformedLines != 1 || info.Diagnostics.UnsupportedEvents != 1 {
		t.Fatalf("Diagnostics = %+v, want malformed=1 unsupported=1", info.Diagnostics)
	}

	// Tools: only read (1 ok) and mcp__docs__search (1 failure); bashExecution excluded.
	tools, err := src.Tools(ctx, stats.PeriodQuery{Period: "all"})
	if err != nil {
		t.Fatalf("Tools: %v", err)
	}
	if len(tools.Tools) != 2 {
		t.Fatalf("Tools len = %d (%+v), want 2", len(tools.Tools), tools.Tools)
	}
	toolMap := map[string]stats.ToolEntry{}
	for _, entry := range tools.Tools {
		toolMap[entry.Name] = entry
	}
	if toolMap["read"].Invocations != 1 || toolMap["read"].Successes != 1 || toolMap["read"].Failures != 0 {
		t.Fatalf("read tool = %+v", toolMap["read"])
	}
	if toolMap["mcp__docs__search"].Invocations != 1 || toolMap["mcp__docs__search"].Failures != 1 {
		t.Fatalf("mcp tool = %+v", toolMap["mcp__docs__search"])
	}

	// Sessions: title from session_info.
	sessions, err := src.Sessions(ctx, stats.SessionQuery{Period: "all"})
	if err != nil || sessions.Total != 1 || sessions.Sessions[0].Title != "Refactor monitor catalog" {
		t.Fatalf("Sessions = %+v, err=%v", sessions, err)
	}

	// Message detail checks: base64 image stripped, thinkingSignature absent, nestedCalls metadata & tool time populated.
	uDetail, err := src.MessageByID(ctx, "pi:sess-full:u:u1")
	if err != nil || uDetail == nil {
		t.Fatalf("MessageByID(u1) = %+v, err=%v", uDetail, err)
	}
	joinedUser := ""
	for _, p := range uDetail.Content.TextParts {
		joinedUser += p.Text
	}
	if strings.Contains(joinedUser, strings.Repeat("A", 100)) || !strings.Contains(joinedUser, "[image: image/png") {
		t.Fatalf("expected stripped image placeholder, got %q", joinedUser)
	}

	aDetail, err := src.MessageByID(ctx, "pi:sess-full:a:a1")
	if err != nil || aDetail == nil {
		t.Fatalf("MessageByID(a1) = %+v, err=%v", aDetail, err)
	}
	if len(aDetail.Content.ReasoningParts) != 1 || strings.Contains(aDetail.Content.ReasoningParts[0].Text, "opaque_sig_secret") {
		t.Fatalf("unexpected reasoning parts: %+v", aDetail.Content.ReasoningParts)
	}
	if len(aDetail.Content.ToolParts) != 2 || aDetail.Content.ToolParts[0].State.Time == nil || aDetail.Content.ToolParts[0].State.Time.End-aDetail.Content.ToolParts[0].State.Time.Start != 250 {
		t.Fatalf("unexpected tool parts timing: %+v", aDetail.Content.ToolParts)
	}
	if aDetail.Content.ToolParts[0].State.Metadata["nested_call_count"] != 1 {
		t.Fatalf("expected nested_call_count=1, got %+v", aDetail.Content.ToolParts[0].State.Metadata)
	}

	// Projects & ProjectByID
	projs, err := src.Projects(ctx, stats.PeriodQuery{Period: "all"})
	if err != nil || len(projs.Projects) != 1 || projs.Projects[0].ProjectName != "demo-app" {
		t.Fatalf("Projects = %+v, err=%v", projs, err)
	}
	pDetail, err := src.ProjectByID(ctx, projs.Projects[0].ProjectID, stats.PeriodQuery{Period: "all"}, 1, 10)
	if err != nil || pDetail == nil || pDetail.TotalSessions != 1 {
		t.Fatalf("ProjectByID = %+v, err=%v", pDetail, err)
	}

	// Daily & DailyDimension
	daily, err := src.Daily(ctx, stats.PeriodQuery{Period: "all"})
	if err != nil || len(daily.Days) != 1 || daily.Days[0].Requests != 7 {
		t.Fatalf("Daily = %+v, err=%v", daily, err)
	}
	for _, dim := range []string{"model", "tool", "project"} {
		dd, err := src.DailyDimension(ctx, dim, stats.PeriodQuery{Period: "all"})
		if err != nil || len(dd.Days) == 0 {
			t.Fatalf("DailyDimension(%s) = %+v, err=%v", dim, dd, err)
		}
	}
	if _, err := src.DailyDimension(ctx, "processing_mode", stats.PeriodQuery{Period: "all"}); err == nil {
		t.Fatalf("expected processing_mode dimension to be rejected for Pi")
	}

	// Models: responseModel overrides requested model on a3
	models, err := src.Models(ctx, stats.PeriodQuery{Period: "all"})
	if err != nil {
		t.Fatalf("Models: %v", err)
	}
	foundOpenRouter := false
	for _, m := range models.Models {
		if m.ProviderID == "openrouter" && m.ModelID == "claude-sonnet-5-5" {
			foundOpenRouter = true
			if m.CostStatus != stats.CostReported {
				t.Errorf("openrouter CostStatus = %q, want reported", m.CostStatus)
			}
		}
	}
	if !foundOpenRouter {
		t.Fatalf("expected openrouter/claude-sonnet-5-5 in Models, got %+v", models.Models)
	}
}

func TestPiV1AndV2InMemoryMigrationIsStrictlyReadOnly(t *testing.T) {
	t.Setenv(config.EnvPiSessionDir, "")
	v1Content := strings.Join([]string{
		`{"type":"session","id":"v1-sess","timestamp":"2025-11-01T10:00:00.000Z","cwd":"/work/legacy"}`,
		`{"type":"message","timestamp":"2025-11-01T10:00:01.000Z","message":{"role":"user","content":"legacy prompt","timestamp":1761991201000}}`,
		`{"type":"message","timestamp":"2025-11-01T10:00:02.000Z","message":{"role":"assistant","provider":"anthropic","model":"claude-sonnet-4-5","stopReason":"stop","timestamp":1761991202000,"content":[{"type":"text","text":"legacy reply"}],"usage":{"input":100,"output":40,"cacheRead":0,"cacheWrite":0,"totalTokens":140,"cost":{"input":0.0003,"output":0.0006,"cacheRead":0,"cacheWrite":0,"total":0.0009}}}}`,
		`{"type":"message","timestamp":"2025-11-01T10:00:03.000Z","message":{"role":"hookMessage","customType":"legacy-hook","content":"ignored","display":true,"timestamp":1761991203000}}`,
		`{"type":"compaction","timestamp":"2025-11-01T10:00:04.000Z","summary":"sum","firstKeptEntryIndex":1,"tokensBefore":140,"usage":{"input":50,"output":20,"cacheRead":0,"cacheWrite":0,"totalTokens":70,"cost":{"input":0.00015,"output":0.0003,"cacheRead":0,"cacheWrite":0,"total":0.00045}}}`,
	}, "\n") + "\n"

	relPath := "sessions/--work-legacy--/2025-11-01T10-00-00-000Z_v1-sess.jsonl"
	home := writePiFixture(t, map[string]string{relPath: v1Content})
	fullPath := filepath.Join(home, filepath.FromSlash(relPath))
	beforeInfo, err := os.Stat(fullPath)
	if err != nil {
		t.Fatal(err)
	}

	src := New(Options{PiHome: home})
	ov, err := src.Overview(context.Background(), stats.PeriodQuery{Period: "all"})
	if err != nil {
		t.Fatalf("Overview(v1): %v", err)
	}
	if ov.Sessions != 1 || ov.Messages != 3 || ov.Requests != 2 || ov.Tokens.Input != 150 || ov.Tokens.Output != 60 {
		t.Fatalf("unexpected v1 overview: %+v", ov)
	}

	// Confirm the file on disk was NOT mutated.
	afterBytes, err := os.ReadFile(fullPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(afterBytes) != v1Content {
		t.Fatalf("v1 session file was unexpectedly modified on disk")
	}
	afterInfo, err := os.Stat(fullPath)
	if err != nil {
		t.Fatal(err)
	}
	if !afterInfo.ModTime().Equal(beforeInfo.ModTime()) {
		t.Fatalf("v1 session mtime changed from %v to %v", beforeInfo.ModTime(), afterInfo.ModTime())
	}
}
