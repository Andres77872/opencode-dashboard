package pi

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"opencode-dashboard/internal/config"
	"opencode-dashboard/internal/stats"
)

func parentLines() []string {
	return []string{
		`{"type":"session","version":3,"id":"parent-1","timestamp":"2026-12-01T10:00:00.000Z","cwd":"/work/forkproj"}`,
		`{"type":"message","id":"u1","parentId":null,"timestamp":"2026-12-01T10:00:01.000Z","message":{"role":"user","content":"Parent prompt","timestamp":1796119201000}}`,
		`{"type":"message","id":"a1","parentId":"u1","timestamp":"2026-12-01T10:00:02.000Z","message":{"role":"assistant","provider":"anthropic","model":"claude-sonnet-5-5","responseId":"resp_p1","stopReason":"stop","timestamp":1796119202000,"content":[{"type":"text","text":"PARENT_REPLY"}],"usage":{"input":1000,"output":200,"cacheRead":0,"cacheWrite":0,"totalTokens":1200,"cost":{"input":0.003,"output":0.003,"cacheRead":0,"cacheWrite":0,"total":0.006,"totalFromProvider":false}}}}`,
	}
}

func forkedLines(forkID, forkTS, parentPath, newUserID, newAsstID, newTS, replyText string, newIn, newOut int) []string {
	lines := []string{
		`{"type":"session","version":3,"id":"` + forkID + `","timestamp":"` + forkTS + `","cwd":"/work/forkproj","parentSession":"` + filepath.ToSlash(parentPath) + `"}`,
		// Exact copied ancestor entries with original ids and timestamps (Pi createBranchedSession / forkFrom behavior).
		`{"type":"message","id":"u1","parentId":null,"timestamp":"2026-12-01T10:00:01.000Z","message":{"role":"user","content":"Parent prompt","timestamp":1796119201000}}`,
		`{"type":"message","id":"a1","parentId":"u1","timestamp":"2026-12-01T10:00:02.000Z","message":{"role":"assistant","provider":"anthropic","model":"claude-sonnet-5-5","responseId":"resp_p1","stopReason":"stop","timestamp":1796119202000,"content":[{"type":"text","text":"PARENT_REPLY"}],"usage":{"input":1000,"output":200,"cacheRead":0,"cacheWrite":0,"totalTokens":1200,"cost":{"input":0.003,"output":0.003,"cacheRead":0,"cacheWrite":0,"total":0.006,"totalFromProvider":false}}}}`,
	}
	if newUserID != "" {
		lines = append(lines,
			`{"type":"message","id":"`+newUserID+`","parentId":"a1","timestamp":"`+newTS+`","message":{"role":"user","content":"Fork prompt","timestamp":1796122801000}}`,
			`{"type":"message","id":"`+newAsstID+`","parentId":"`+newUserID+`","timestamp":"`+newTS+`","message":{"role":"assistant","provider":"anthropic","model":"claude-sonnet-5-5","responseId":"resp_`+forkID+`","stopReason":"stop","timestamp":1796122802000,"content":[{"type":"text","text":"`+replyText+`"}],"usage":{"input":`+itoa(newIn)+`,"output":`+itoa(newOut)+`,"cacheRead":0,"cacheWrite":0,"totalTokens":`+itoa(newIn+newOut)+`,"cost":{"input":0.001,"output":0.001,"cacheRead":0,"cacheWrite":0,"total":0.002,"totalFromProvider":false}}}}`,
		)
	}
	return lines
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}

func TestPiForksSuppressReplayedAncestorsWithoutDoubleCount(t *testing.T) {
	t.Setenv(config.EnvPiSessionDir, "")
	root := t.TempDir()
	projDir := filepath.Join(root, "sessions", "--work-forkproj--")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}
	parentPath := filepath.Join(projDir, "2026-12-01T10-00-00-000Z_parent-1.jsonl")
	forkAPath := filepath.Join(projDir, "2026-12-01T11-00-00-000Z_fork-a.jsonl")
	forkBPath := filepath.Join(projDir, "2026-12-01T11-30-00-000Z_fork-b.jsonl")
	emptyClonePath := filepath.Join(projDir, "2026-12-01T11-45-00-000Z_clone-empty.jsonl")

	writeLines := func(path string, lines []string) {
		if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeLines(parentPath, parentLines())
	writeLines(forkAPath, forkedLines("fork-a", "2026-12-01T11:00:00.000Z", parentPath, "fa-u1", "fa-a1", "2026-12-01T11:00:05.000Z", "FORK_A_REPLY", 400, 100))
	writeLines(forkBPath, forkedLines("fork-b", "2026-12-01T11:30:00.000Z", parentPath, "fb-u1", "fb-a1", "2026-12-01T11:30:05.000Z", "FORK_B_REPLY", 600, 150))
	// Empty clone with zero new turns must not inflate session count or double-count.
	writeLines(emptyClonePath, forkedLines("clone-empty", "2026-12-01T11:45:00.000Z", parentPath, "", "", "", "", 0, 0))

	src := New(Options{PiHome: root})
	ctx := context.Background()
	ov, err := src.Overview(ctx, stats.PeriodQuery{Period: "all"})
	if err != nil {
		t.Fatalf("Overview: %v", err)
	}
	// 3 active sessions (parent-1, fork-a, fork-b; clone-empty omitted), 6 messages (3 user + 3 assistant), 3 requests.
	if ov.Sessions != 3 || ov.Messages != 6 || ov.Requests != 3 {
		t.Fatalf("Overview counts = sessions:%d messages:%d requests:%d, want 3/6/3", ov.Sessions, ov.Messages, ov.Requests)
	}
	// Disjoint token sums: parent(1000,200) + forkA(400,100) + forkB(600,150) = (2000, 450)
	if ov.Tokens.Input != 2000 || ov.Tokens.Output != 450 {
		t.Fatalf("Overview tokens = %+v, want input=2000 output=450", ov.Tokens)
	}

	// PARENT_REPLY must appear exactly once across all message details.
	msgs, err := src.Messages(ctx, stats.PeriodQuery{Period: "all"}, 1, 50, stats.DefaultMessageSort())
	if err != nil {
		t.Fatalf("Messages: %v", err)
	}
	parentReplyCount := 0
	for _, m := range msgs.Messages {
		detail, err := src.MessageByID(ctx, m.ID)
		if err != nil || detail == nil {
			t.Fatalf("MessageByID(%s): %v", m.ID, err)
		}
		for _, part := range detail.Content.TextParts {
			if strings.Contains(part.Text, "PARENT_REPLY") {
				parentReplyCount++
			}
		}
	}
	if parentReplyCount != 1 {
		t.Fatalf("PARENT_REPLY occurrences = %d, want 1", parentReplyCount)
	}
}

func TestPiForkWithDeletedParentAndSiblingForksReconstructOnce(t *testing.T) {
	t.Setenv(config.EnvPiSessionDir, "")
	root := t.TempDir()
	projDir := filepath.Join(root, "sessions", "--work-forkproj--")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}
	deletedParentPath := filepath.Join(projDir, "2026-12-01T10-00-00-000Z_deleted-parent.jsonl")
	forkAPath := filepath.Join(projDir, "2026-12-01T11-00-00-000Z_fork-a.jsonl")
	forkBPath := filepath.Join(projDir, "2026-12-01T11-30-00-000Z_fork-b.jsonl")

	if err := os.WriteFile(forkAPath, []byte(strings.Join(forkedLines("fork-a", "2026-12-01T11:00:00.000Z", deletedParentPath, "fa-u1", "fa-a1", "2026-12-01T11:00:05.000Z", "FORK_A_REPLY", 400, 100), "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Single fork with deleted parent reconstructs ancestor history once.
	srcSingle := New(Options{PiHome: root})
	ov1, err := srcSingle.Overview(context.Background(), stats.PeriodQuery{Period: "all"})
	if err != nil {
		t.Fatalf("Overview(single deleted parent): %v", err)
	}
	if ov1.Requests != 2 || ov1.Tokens.Input != 1400 || ov1.Tokens.Output != 300 {
		t.Fatalf("single deleted-parent fork = %+v, want requests=2 in=1400 out=300", ov1)
	}

	// Adding sibling fork B of the same deleted parent must NOT count the deleted parent a second time.
	if err := os.WriteFile(forkBPath, []byte(strings.Join(forkedLines("fork-b", "2026-12-01T11:30:00.000Z", deletedParentPath, "fb-u1", "fb-a1", "2026-12-01T11:30:05.000Z", "FORK_B_REPLY", 600, 150), "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	srcBoth := New(Options{PiHome: root})
	ov2, err := srcBoth.Overview(context.Background(), stats.PeriodQuery{Period: "all"})
	if err != nil {
		t.Fatalf("Overview(sibling deleted parent): %v", err)
	}
	if ov2.Requests != 3 || ov2.Tokens.Input != 2000 || ov2.Tokens.Output != 450 {
		t.Fatalf("sibling deleted-parent forks = %+v, want requests=3 in=2000 out=450", ov2)
	}
}

func TestPiMultiGenerationForkChainAndBoundedParentPullIn(t *testing.T) {
	t.Setenv(config.EnvPiSessionDir, "")
	root := t.TempDir()
	projDir := filepath.Join(root, "sessions", "--work-forkproj--")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}
	pathA := filepath.Join(projDir, "2026-12-01T10-00-00-000Z_gen-a.jsonl")
	pathB := filepath.Join(projDir, "2026-12-01T11-00-00-000Z_gen-b.jsonl")
	pathC := filepath.Join(projDir, "2026-12-01T12-00-00-000Z_gen-c.jsonl")

	linesA := parentLines()
	linesB := forkedLines("gen-b", "2026-12-01T11:00:00.000Z", pathA, "b-u1", "b-a1", "2026-12-01T11:00:05.000Z", "GEN_B", 400, 100)
	// Gen C forks from Gen B, carrying both A and B entries plus its own turn at 12:00:05.
	linesC := append([]string{
		`{"type":"session","version":3,"id":"gen-c","timestamp":"2026-12-01T12:00:00.000Z","cwd":"/work/forkproj","parentSession":"` + filepath.ToSlash(pathB) + `"}`,
	}, linesB[1:]...)
	linesC = append(linesC,
		`{"type":"message","id":"c-u1","parentId":"b-a1","timestamp":"2026-12-01T12:00:05.000Z","message":{"role":"user","content":"Gen C","timestamp":1796126405000}}`,
		`{"type":"message","id":"c-a1","parentId":"c-u1","timestamp":"2026-12-01T12:00:06.000Z","message":{"role":"assistant","provider":"anthropic","model":"claude-sonnet-5-5","responseId":"resp_gen_c","stopReason":"stop","timestamp":1796126406000,"content":[{"type":"text","text":"GEN_C"}],"usage":{"input":300,"output":50,"cacheRead":0,"cacheWrite":0,"totalTokens":350,"cost":{"input":0.001,"output":0.001,"cacheRead":0,"cacheWrite":0,"total":0.002,"totalFromProvider":false}}}}`,
	)

	for path, lines := range map[string][]string{pathA: linesA, pathB: linesB, pathC: linesC} {
		if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// Age A and B mtimes well before the bounded window so only C passes mtime pruning.
	oldA := time.Date(2026, 12, 1, 10, 5, 0, 0, time.UTC)
	oldB := time.Date(2026, 12, 1, 11, 5, 0, 0, time.UTC)
	newC := time.Date(2026, 12, 1, 12, 5, 0, 0, time.UTC)
	_ = os.Chtimes(pathA, oldA, oldA)
	_ = os.Chtimes(pathB, oldB, oldB)
	_ = os.Chtimes(pathC, newC, newC)

	src := New(Options{PiHome: root})
	ctx := context.Background()

	// Full chain: A(1000,200) + B(400,100) + C(300,50) = (1700, 350), 3 requests.
	fullOv, err := src.Overview(ctx, stats.PeriodQuery{Period: "all"})
	if err != nil {
		t.Fatalf("Overview(all): %v", err)
	}
	if fullOv.Requests != 3 || fullOv.Tokens.Input != 1700 || fullOv.Tokens.Output != 350 {
		t.Fatalf("full chain overview = %+v, want requests=3 in=1700 out=350", fullOv)
	}

	// Bounded load from 11:30: prunes A and B by mtime, pulls them transitively
	// for lineage deduplication, and counts ONLY Gen C's turn inside [11:30, now).
	srcBounded := New(Options{PiHome: root})
	from := time.Date(2026, 12, 1, 11, 30, 0, 0, time.UTC)
	boundedOv, err := srcBounded.Overview(ctx, stats.PeriodQuery{FromTime: from})
	if err != nil {
		t.Fatalf("Overview(bounded): %v", err)
	}
	if boundedOv.Requests != 1 || boundedOv.Tokens.Input != 300 || boundedOv.Tokens.Output != 50 {
		t.Fatalf("bounded fork overview = %+v, want requests=1 in=300 out=50", boundedOv)
	}
}
