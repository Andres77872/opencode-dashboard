package web

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"opencode-dashboard/internal/config"
	"opencode-dashboard/internal/pricingalias"
	"opencode-dashboard/internal/quota"
	"opencode-dashboard/internal/source"
	"opencode-dashboard/internal/source/pi"
	"opencode-dashboard/internal/stats"
)

func TestSourceAwarePiAPIRoutingConfigAliasesAndZeroQuotas(t *testing.T) {
	t.Setenv(config.EnvPiSessionDir, "")
	piHome := writeWebPiFixture(t)
	ctx := context.Background()

	settings, err := pricingalias.Open(ctx, filepath.Join(t.TempDir(), "settings.sqlite"))
	if err != nil {
		t.Fatalf("open settings: %v", err)
	}
	defer settings.Close()

	rates := source.NewCatalogIndex()
	opencodeSource := newHandlerFakeSource(source.SourceOpenCode, true, 999)
	piSource := pi.New(pi.Options{
		PiHome:         piHome,
		PathSource:     "test Pi fixture",
		PricingAliases: settings,
		PricingRates:   rates,
	})

	registry := source.NewRegistry(source.SourceOpenCode)
	if err := registry.ConfigurePreferences(settings, nil); err != nil {
		t.Fatal(err)
	}
	if err := registry.Register(opencodeSource); err != nil {
		t.Fatal(err)
	}
	if err := registry.Register(piSource); err != nil {
		t.Fatal(err)
	}
	rates.Bind(registry)

	quotaService := quota.NewService(quota.Options{
		CodexHome:          filepath.Join(t.TempDir(), "missing-codex"),
		ClaudeSnapshotPath: filepath.Join(t.TempDir(), "missing-claude.json"),
		KimiHome:           filepath.Join(t.TempDir(), "missing-kimi"),
		MiniMaxAuthPath:    filepath.Join(t.TempDir(), "missing-auth.json"),
		SourceEnabled:      registry.Enabled,
	})

	server := NewServer(ServerOptions{
		Registry:       registry,
		Quotas:         quotaService,
		PricingAliases: settings,
		PricingRates:   rates,
		SourceSettings: settings,
	})
	handler := server.Handler

	t.Run("sources metadata exposes Pi", func(t *testing.T) {
		var body source.SourceListResponse
		getHandlerJSON(t, handler, "/api/v1/sources", &body)
		byID := make(map[source.SourceID]source.SourceInfo, len(body.Sources))
		for _, info := range body.Sources {
			byID[info.ID] = info
		}
		piInfo, ok := byID[source.SourcePi]
		if !ok {
			t.Fatalf("sources response missing pi: %#v", body.Sources)
		}
		if !piInfo.Available || piInfo.Kind != "jsonl" || !piInfo.ReadOnly || !piInfo.LocalOnly || piInfo.DataLayout != "pi-jsonl-tree-v3" {
			t.Errorf("unexpected Pi source metadata: %#v", piInfo)
		}
	})

	t.Run("overview, daily, models, tools, projects, sessions, messages, config all work and redact secrets", func(t *testing.T) {
		var ov stats.OverviewStats
		getHandlerJSON(t, handler, "/api/v1/overview?source=pi&period=all", &ov)
		if ov.SourceID != "pi" || ov.Sessions != 1 || ov.Requests != 2 {
			t.Fatalf("Pi overview = %+v, want 1 session & 2 requests", ov)
		}
		if ov.RequestAccounting == nil || ov.RequestAccounting.UsageRecorded != 1 || ov.RequestAccounting.UsageUnavailable != 1 || ov.RequestAccounting.UsageUnavailableReasons.Cancelled != 1 {
			t.Fatalf("Pi overview request_accounting = %+v", ov.RequestAccounting)
		}

		var projects stats.ProjectStats
		getHandlerJSON(t, handler, "/api/v1/projects?source=pi&period=all", &projects)
		if len(projects.Projects) != 1 || projects.Projects[0].ProjectName != "web-pi-proj" {
			t.Fatalf("Pi projects = %+v", projects)
		}

		projectDetailPath := "/api/v1/projects/" + url.PathEscape(projects.Projects[0].ProjectID) + "?source=pi&period=all"
		for _, path := range []string{
			"/api/v1/overview/all?period=all",
			"/api/v1/daily?source=pi&period=all",
			"/api/v1/daily?source=pi&period=all&dimension=model",
			"/api/v1/daily?source=pi&period=all&dimension=tool",
			"/api/v1/daily?source=pi&period=all&dimension=project",
			"/api/v1/models?source=pi&period=all",
			"/api/v1/tools?source=pi&period=all",
			projectDetailPath,
			"/api/v1/sessions?source=pi&period=all",
			"/api/v1/sessions/web-pi-1?source=pi",
			"/api/v1/messages?source=pi&period=all",
			"/api/v1/messages/" + url.PathEscape("pi:web-pi-1:a:a1") + "?source=pi",
		} {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, testOrigin+path, nil)
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s status = %d; body=%s", path, rec.Code, rec.Body.String())
			}
			if strings.Contains(rec.Body.String(), "MUST_NOT_LEAK") {
				t.Fatalf("GET %s leaked canary secret", path)
			}
		}

		// Config redacts models.json and excludes auth.json completely.
		var cfg stats.ConfigView
		getHandlerJSON(t, handler, "/api/v1/config?source=pi", &cfg)
		if !cfg.Exists || !cfg.Redacted {
			t.Fatalf("Pi config = %+v, want exists & redacted", cfg)
		}
		if strings.Contains(cfg.Raw, "MUST_NOT_LEAK") {
			t.Fatalf("Pi config leaked canary secret:\n%s", cfg.Raw)
		}
	})

	t.Run("pricing aliases endpoint supports Pi", func(t *testing.T) {
		var resp PricingAliasesResponse
		getHandlerJSON(t, handler, "/api/v1/pricing/aliases?source=pi", &resp)
		if !resp.Supported || len(resp.Catalog.Models) == 0 {
			t.Fatalf("expected Pi pricing aliases supported with non-empty catalog, got %+v", resp)
		}

		payload := `{"source_id":"pi","provider_id":"openai-codex","model_id":"gpt-6.2-sol","target_source_id":"pi","target_model_id":"gemini-4-neon"}`
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, testOrigin+"/api/v1/pricing/aliases", bytes.NewBufferString(payload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", testOrigin)
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST /api/v1/pricing/aliases status = %d; body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("quotas endpoint never exposes Pi", func(t *testing.T) {
		var qResp quota.Response
		getHandlerJSON(t, handler, "/api/v1/quotas", &qResp)
		for _, p := range qResp.Providers {
			if p.Provider == "pi" || p.SourceID == source.SourcePi {
				t.Fatalf("Pi must not have a quota monitor; found %+v", p)
			}
		}
	})

	t.Run("source enable/disable toggle works for Pi", func(t *testing.T) {
		toggle := func(enabled bool) int {
			body := `{"enabled":false}`
			if enabled {
				body = `{"enabled":true}`
			}
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPut, testOrigin+"/api/v1/sources/pi", bytes.NewBufferString(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Origin", testOrigin)
			handler.ServeHTTP(rec, req)
			return rec.Code
		}
		if code := toggle(false); code != http.StatusOK {
			t.Fatalf("PUT /api/v1/sources/pi (disable) = %d", code)
		}
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, testOrigin+"/api/v1/overview?source=pi&period=all", nil)
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusConflict {
			t.Fatalf("GET disabled Pi overview status = %d, want 409; body=%s", rec.Code, rec.Body.String())
		}
		if code := toggle(true); code != http.StatusOK {
			t.Fatalf("PUT /api/v1/sources/pi (enable) = %d", code)
		}
	})
}

func writeWebPiFixture(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	files := map[string]string{
		"auth.json":     `{"openai-codex":{"type":"oauth","access":"MUST_NOT_LEAK_AUTH"}}`,
		"settings.json": `{"defaultProvider":"openai-codex","defaultModel":"gpt-6.2-sol"}`,
		"models.json":   `{"providers":{"gw":{"apiKey":"MUST_NOT_LEAK_API_KEY","baseUrl":"https://gw.example.com/v1"}}}`,
		"sessions/--work-web-pi-proj--/2026-12-09T10-00-00-000Z_web-pi-1.jsonl": strings.Join([]string{
			`{"type":"session","version":3,"id":"web-pi-1","timestamp":"2026-12-09T10:00:00.000Z","cwd":"/work/web-pi-proj"}`,
			`{"type":"message","id":"u1","parentId":null,"timestamp":"2026-12-09T10:00:01.000Z","message":{"role":"user","content":"Check MUST_NOT_LEAK_PROMPT","timestamp":1796810401000}}`,
			`{"type":"message","id":"a1","parentId":"u1","timestamp":"2026-12-09T10:00:02.000Z","message":{"role":"assistant","provider":"openai-codex","model":"gpt-6.2-sol","stopReason":"toolUse","timestamp":1796810402000,"content":[{"type":"toolCall","id":"c1","name":"read","arguments":{"path":"/work/web-pi-proj/a.go"}}],"usage":{"input":200,"output":60,"reasoning":20,"cacheRead":800,"cacheWrite":0,"totalTokens":1060,"cost":{"total":0.001,"totalFromProvider":false}}}}`,
			`{"type":"message","id":"tr1","parentId":"a1","timestamp":"2026-12-09T10:00:03.000Z","message":{"role":"toolResult","toolCallId":"c1","toolName":"read","content":[{"type":"text","text":"ok"}],"isError":false,"timestamp":1796810403000}}`,
			`{"type":"message","id":"a2","parentId":"tr1","timestamp":"2026-12-09T10:00:04.000Z","message":{"role":"assistant","provider":"google-ai-ultra","model":"gemini-4-neon","stopReason":"aborted","errorMessage":"Operation aborted","timestamp":1796810404000,"content":[],"usage":{"input":0,"output":0,"cacheRead":0,"cacheWrite":0,"totalTokens":0,"cost":{"total":0}}}}`,
		}, "\n") + "\n",
	}
	for rel, content := range files {
		full := filepath.Join(home, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return home
}
