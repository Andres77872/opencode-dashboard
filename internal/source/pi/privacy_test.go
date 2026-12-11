package pi

import (
	"context"
	"encoding/json"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"opencode-dashboard/internal/config"
	"opencode-dashboard/internal/stats"
)

func TestPiZeroAuthAccessAndConfigRedaction(t *testing.T) {
	t.Setenv(config.EnvPiSessionDir, "")
	canary := "MUST_NOT_LEAK_OAUTH_TOKEN_9999"
	home := writePiFixture(t, map[string]string{
		"auth.json":         `{"openai-codex":{"type":"oauth","access":"` + canary + `","refresh":"` + canary + `"}}`,
		"models-store.json": `{"openai-codex":{"models":[{"id":"cached-model"}]}}`,
		"trust.json":        `{"/Users/secret/repo":true}`,
		"settings.json":     `{"defaultProvider":"openai-codex","defaultModel":"gpt-6.2-sol","compaction":{"enabled":true,"reserveTokens":16384,"keepRecentTokens":20000}}`,
		"models.json": `{
			"providers": {
				"custom-gw": {
					"baseUrl": "https://alice:superpass@gateway.example.com/v1",
					"apiKey": "!pass show api/custom",
					"headers": {"Authorization": "Bearer abcdefghijklmnop123456"},
					"models": [{"id": "m1", "maxTokens": 8192}]
				}
			}
		}`,
		"mcp.json": `{
			"mcpServers": {
				"docs": {
					"url": "https://docs.example.com/mcp",
					"headers": {"X-Api-Key": "sk-secret-value-1234567890"},
					"env": {"DOCS_TOKEN": "tok-super-secret"}
				}
			}
		}`,
		"sessions/--work-priv--/2026-12-09T10-00-00-000Z_priv1.jsonl": strings.Join([]string{
			`{"type":"session","version":3,"id":"priv1","timestamp":"2026-12-09T10:00:00.000Z","cwd":"/Users/alice/private-repo"}`,
			`{"type":"message","id":"u1","parentId":null,"timestamp":"2026-12-09T10:00:01.000Z","message":{"role":"user","content":"Check api_key=sk-1234567890abcdef and Bearer secretTokenValue123456 at /Users/alice/private-repo/secret.env","timestamp":1796810401000}}`,
			`{"type":"message","id":"a1","parentId":"u1","timestamp":"2026-12-09T10:00:02.000Z","message":{"role":"assistant","provider":"anthropic","model":"claude-sonnet-5-5","stopReason":"stop","timestamp":1796810402000,"content":[{"type":"text","text":"Checked /Users/alice/private-repo/main.go"}],"usage":{"input":100,"output":20,"cacheRead":0,"cacheWrite":0,"totalTokens":120,"cost":{"total":0.0006,"totalFromProvider":false}}}}`,
		}, "\n") + "\n",
	})

	// Make auth.json unreadable (0000) when not running as root to prove the
	// adapter never even opens or reads auth.json across any method.
	authPath := filepath.Join(home, "auth.json")
	if os.Geteuid() != 0 {
		if err := os.Chmod(authPath, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(authPath, 0o600) })
	}

	src := New(Options{PiHome: home})
	ctx := context.Background()

	// Exercise all primary read paths — none may error or leak auth.json.
	if !src.Info(ctx).Available {
		t.Fatal("expected Pi source available")
	}
	if _, err := src.Overview(ctx, stats.PeriodQuery{Period: "all"}); err != nil {
		t.Fatalf("Overview failed with 0000 auth.json: %v", err)
	}
	cfgView, err := src.Config(ctx)
	if err != nil {
		t.Fatalf("Config failed with 0000 auth.json: %v", err)
	}
	if !cfgView.Exists || !cfgView.Redacted {
		t.Fatalf("expected existing redacted config view, got %+v", cfgView)
	}
	if len(cfgView.MergedPaths) != 3 {
		t.Fatalf("MergedPaths = %v, want settings.json + models.json + mcp.json", cfgView.MergedPaths)
	}
	for _, leak := range []string{canary, "superpass", "!pass show", "abcdefghijklmnop123456", "sk-secret-value-1234567890", "tok-super-secret", "cached-model", "auth.json"} {
		if strings.Contains(cfgView.Raw, leak) {
			t.Fatalf("Config.Raw leaked sensitive/excluded content %q:\n%s", leak, cfgView.Raw)
		}
	}
	// Benign token-limit settings must NOT be over-redacted.
	if !strings.Contains(cfgView.Raw, "16384") || !strings.Contains(cfgView.Raw, "8192") {
		t.Fatalf("benign token limits were unexpectedly redacted:\n%s", cfgView.Raw)
	}

	// Transcript message redaction.
	uDetail, err := src.MessageByID(ctx, "pi:priv1:u:u1")
	if err != nil || uDetail == nil {
		t.Fatalf("MessageByID(u1): %v", err)
	}
	text := uDetail.Content.TextParts[0].Text
	for _, leak := range []string{"sk-1234567890abcdef", "secretTokenValue123456", "/Users/alice/private-repo"} {
		if strings.Contains(text, leak) {
			t.Fatalf("MessageDetail leaked %q in %q", leak, text)
		}
	}

	// Consolidation boundary must strip session titles and never carry raw text.
	cons, err := src.ConsolidationData(ctx, stats.PeriodQuery{Period: "all"})
	if err != nil {
		t.Fatalf("ConsolidationData: %v", err)
	}
	encoded, err := json.Marshal(cons)
	if err != nil {
		t.Fatal(err)
	}
	rawCons := string(encoded)
	for _, leak := range []string{"Check api_key", "sk-1234567890abcdef", "/Users/alice/private-repo", "Checked", canary} {
		if strings.Contains(rawCons, leak) {
			t.Fatalf("ConsolidationData leaked %q in %s", leak, rawCons)
		}
	}
	for _, sess := range cons.Sessions {
		if sess.Title != "" {
			t.Errorf("ConsolidationData session title = %q, want empty", sess.Title)
		}
	}
	for _, msg := range cons.Messages {
		if msg.Entry.SessionTitle != "" {
			t.Errorf("ConsolidationData message SessionTitle = %q, want empty", msg.Entry.SessionTitle)
		}
	}
}

// TestPiPackageHasZeroNetworkAndQuotaImports enforces the non-negotiable
// ToS/local-only architecture: internal/source/pi must never import net/http,
// net, or internal/quota.
func TestPiPackageHasZeroNetworkAndQuotaImports(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, imp := range file.Imports {
			path := strings.Trim(imp.Path.Value, `"`)
			if path == "net" || path == "net/http" || strings.HasPrefix(path, "net/http/") || strings.Contains(path, "/quota") {
				t.Fatalf("%s imports forbidden package %q; Pi adapter must stay strictly local-only with zero network/quota calls", name, path)
			}
		}
	}
}
