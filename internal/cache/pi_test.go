package cache

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"opencode-dashboard/internal/config"
	"opencode-dashboard/internal/source"
	"opencode-dashboard/internal/source/pi"
	"opencode-dashboard/internal/stats"
)

func writePiCacheFixture(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPiFingerprintTracksSessionsAndCustomSessionDir(t *testing.T) {
	t.Setenv(config.EnvPiSessionDir, "")
	home := t.TempDir()
	customSessions := filepath.Join(t.TempDir(), "custom-sessions")
	sessionFile := filepath.Join(customSessions, "2026-12-09T10-00-00-000Z_s1.jsonl")
	writePiCacheFixture(t, customSessions, map[string]string{
		"2026-12-09T10-00-00-000Z_s1.jsonl": strings.Join([]string{
			`{"type":"session","version":3,"id":"s1","timestamp":"2026-12-09T10:00:00.000Z","cwd":"/work/app"}`,
			`{"type":"message","id":"u1","parentId":null,"timestamp":"2026-12-09T10:00:01.000Z","message":{"role":"user","content":"hi","timestamp":1796810401000}}`,
		}, "\n") + "\n",
	})
	// Place an auth.json and verify changing it does NOT alter the fingerprint.
	writePiCacheFixture(t, home, map[string]string{
		"auth.json": `{"openai-codex":{"type":"oauth","access":"v1"}}`,
	})

	ctx := context.Background()
	src := pi.New(pi.Options{PiHome: home, SessionDir: customSessions})
	info := src.Info(ctx)
	fp1, err := sourceFingerprintFor(ctx, src, info)
	if err != nil {
		t.Fatalf("sourceFingerprintFor(1): %v", err)
	}

	// Mutating auth.json must not affect fingerprint.
	writePiCacheFixture(t, home, map[string]string{
		"auth.json": `{"openai-codex":{"type":"oauth","access":"v2-changed"}}`,
	})
	fpAfterAuth, err := sourceFingerprintFor(ctx, src, info)
	if err != nil {
		t.Fatalf("sourceFingerprintFor(after auth): %v", err)
	}
	if fpAfterAuth != fp1 {
		t.Fatalf("fingerprint changed after auth.json edit: %s vs %s", fp1, fpAfterAuth)
	}

	// Appending to custom session file MUST change data digest while keeping pricing identity intact.
	f, err := os.OpenFile(sessionFile, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(`{"type":"message","id":"a1","parentId":"u1","timestamp":"2026-12-09T10:00:02.000Z","message":{"role":"assistant","provider":"anthropic","model":"claude-sonnet-5-5","stopReason":"stop","timestamp":1796810402000,"content":[{"type":"text","text":"ok"}],"usage":{"input":10,"output":5,"cacheRead":0,"cacheWrite":0,"totalTokens":15,"cost":{"total":0.0001,"totalFromProvider":false}}}}` + "\n")
	_ = f.Close()

	fp2, err := sourceFingerprintFor(ctx, src, info)
	if err != nil {
		t.Fatalf("sourceFingerprintFor(2): %v", err)
	}
	if fp2 == fp1 {
		t.Fatalf("expected fingerprint to change after custom sessionDir write")
	}
	if pricingIdentityChanged(fp1, fp2, rebuildIdentity(info)) {
		t.Fatalf("data write should not alter pricing identity")
	}

	// Changing PricingSnapshotID must trigger pricingIdentityChanged.
	infoRepriced := info
	infoRepriced.CostPolicy.PricingSnapshotID = info.CostPolicy.PricingSnapshotID + "+aliases-deadbeef"
	fp3, err := sourceFingerprintFor(ctx, src, infoRepriced)
	if err != nil {
		t.Fatalf("sourceFingerprintFor(3): %v", err)
	}
	if !pricingIdentityChanged(fp2, fp3, rebuildIdentity(infoRepriced)) {
		t.Fatalf("expected pricingIdentityChanged when PricingSnapshotID changes")
	}
}

func TestPiCacheConsolidationAndGapMergeParity(t *testing.T) {
	t.Setenv(config.EnvPiSessionDir, "")
	home := t.TempDir()
	now := time.Now().UTC().Truncate(time.Hour)
	oldTime := now.Add(-24 * time.Hour)
	recentTime := now.Add(-15 * time.Minute)
	cutoff := now.Add(-6 * time.Hour)

	writePiCacheFixture(t, home, map[string]string{
		"sessions/--work-proj--/old.jsonl": strings.Join([]string{
			`{"type":"session","version":3,"id":"old-s","timestamp":"` + oldTime.Format(time.RFC3339Nano) + `","cwd":"/work/proj"}`,
			`{"type":"message","id":"ou1","parentId":null,"timestamp":"` + oldTime.Add(time.Second).Format(time.RFC3339Nano) + `","message":{"role":"user","content":"old q","timestamp":` + formatMS(oldTime.Add(time.Second)) + `}}`,
			`{"type":"message","id":"oa1","parentId":"ou1","timestamp":"` + oldTime.Add(2*time.Second).Format(time.RFC3339Nano) + `","message":{"role":"assistant","provider":"openai-codex","model":"gpt-6.2-sol","stopReason":"stop","timestamp":` + formatMS(oldTime.Add(2*time.Second)) + `,"content":[{"type":"toolCall","id":"tc1","name":"read","arguments":{}},{"type":"text","text":"old a"}],"usage":{"input":200,"output":50,"reasoning":20,"cacheRead":1000,"cacheWrite":0,"totalTokens":1250,"cost":{"total":0.001,"totalFromProvider":false}}}}`,
			`{"type":"message","id":"otr1","parentId":"oa1","timestamp":"` + oldTime.Add(3*time.Second).Format(time.RFC3339Nano) + `","message":{"role":"toolResult","toolCallId":"tc1","toolName":"read","content":[{"type":"text","text":"ok"}],"isError":false,"timestamp":` + formatMS(oldTime.Add(3*time.Second)) + `}}`,
			`{"type":"message","id":"oa2","parentId":"otr1","timestamp":"` + oldTime.Add(4*time.Second).Format(time.RFC3339Nano) + `","message":{"role":"assistant","provider":"google-ai-ultra","model":"gemini-4-neon","stopReason":"aborted","errorMessage":"Operation aborted","timestamp":` + formatMS(oldTime.Add(4*time.Second)) + `,"content":[],"usage":{"input":0,"output":0,"cacheRead":0,"cacheWrite":0,"totalTokens":0,"cost":{"total":0}}}}`,
		}, "\n") + "\n",
		"sessions/--work-proj--/recent.jsonl": strings.Join([]string{
			`{"type":"session","version":3,"id":"rec-s","timestamp":"` + recentTime.Format(time.RFC3339Nano) + `","cwd":"/work/proj"}`,
			`{"type":"message","id":"ru1","parentId":null,"timestamp":"` + recentTime.Add(time.Second).Format(time.RFC3339Nano) + `","message":{"role":"user","content":"new q","timestamp":` + formatMS(recentTime.Add(time.Second)) + `}}`,
			`{"type":"message","id":"ra1","parentId":"ru1","timestamp":"` + recentTime.Add(2*time.Second).Format(time.RFC3339Nano) + `","message":{"role":"assistant","provider":"anthropic","model":"claude-sonnet-5-5","stopReason":"stop","timestamp":` + formatMS(recentTime.Add(2*time.Second)) + `,"content":[{"type":"text","text":"new a"}],"usage":{"input":300,"output":80,"reasoning":10,"cacheRead":500,"cacheWrite":50,"totalTokens":930,"cost":{"total":0.002,"totalFromProvider":false}}}}`,
		}, "\n") + "\n",
	})

	ctx := context.Background()
	live := pi.New(pi.Options{PiHome: home})
	store, err := Open(ctx, filepath.Join(t.TempDir(), "cache.sqlite"))
	if err != nil {
		t.Fatalf("Open cache: %v", err)
	}
	defer store.Close()

	if _, err := store.SyncSourceWithOptions(ctx, live, SyncOptions{Mode: SyncModeRebuild, Cutoff: cutoff}); err != nil {
		t.Fatalf("SyncSourceWithOptions(pi): %v", err)
	}

	wrapped := WrapSource(store, live)
	defer wrapped.Close()

	liveOv, err := live.Overview(ctx, stats.PeriodQuery{Period: "all"})
	if err != nil {
		t.Fatalf("live.Overview: %v", err)
	}
	cachedOv, err := wrapped.Overview(ctx, stats.PeriodQuery{Period: "all"})
	if err != nil {
		t.Fatalf("wrapped.Overview: %v", err)
	}

	if cachedOv.Sessions != liveOv.Sessions || cachedOv.Messages != liveOv.Messages || cachedOv.Requests != liveOv.Requests {
		t.Fatalf("cached vs live counts mismatch: cached=%+v live=%+v", cachedOv, liveOv)
	}
	if cachedOv.Tokens != liveOv.Tokens {
		t.Fatalf("cached vs live tokens mismatch: cached=%+v live=%+v", cachedOv.Tokens, liveOv.Tokens)
	}
	if math.Abs(cachedOv.Cost-liveOv.Cost) > 1e-9 {
		t.Fatalf("cached vs live cost mismatch: cached=%.9f live=%.9f", cachedOv.Cost, liveOv.Cost)
	}
	if cachedOv.RequestAccounting == nil ||
		cachedOv.RequestAccounting.UsageRecorded != 2 ||
		cachedOv.RequestAccounting.UsageUnavailable != 1 ||
		cachedOv.RequestAccounting.UsageUnavailableReasons.Cancelled != 1 {
		t.Fatalf("cached RequestAccounting = %+v", cachedOv.RequestAccounting)
	}

	// Model-filtered overview works via the consolidated cache.
	filteredOv, err := wrapped.Overview(ctx, stats.PeriodQuery{Period: "all", Model: "gpt-6.2-sol", Provider: "openai-codex"})
	if err != nil {
		t.Fatalf("filtered Overview: %v", err)
	}
	if filteredOv.Requests != 1 || filteredOv.Tokens.Input != 200 || filteredOv.Tokens.Reasoning != 20 || filteredOv.Tokens.Output != 30 {
		t.Fatalf("filtered Overview = %+v", filteredOv)
	}

	// Tools round-trip through cache + gap merge.
	tools, err := wrapped.Tools(ctx, stats.PeriodQuery{Period: "all"})
	if err != nil || len(tools.Tools) != 1 || tools.Tools[0].Name != "read" || tools.Tools[0].Successes != 1 {
		t.Fatalf("cached Tools = %+v, err=%v", tools, err)
	}

	// Verify NeedsSync reports up to date immediately after sync.
	need, err := store.NeedsSync(ctx, live)
	if err != nil || need.Needed {
		t.Fatalf("NeedsSync immediately after sync = %+v, err=%v", need, err)
	}
	_ = source.SourcePi
}

func formatMS(t time.Time) string {
	ms := t.UnixMilli()
	if ms == 0 {
		return "0"
	}
	var digits []byte
	for ms > 0 {
		digits = append([]byte{byte('0' + ms%10)}, digits...)
		ms /= 10
	}
	return string(digits)
}
