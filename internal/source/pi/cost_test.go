package pi

import (
	"context"
	"math"
	"path/filepath"
	"strings"
	"testing"

	"opencode-dashboard/internal/config"
	"opencode-dashboard/internal/pricingalias"
	"opencode-dashboard/internal/source"
	"opencode-dashboard/internal/source/claudecode"
	"opencode-dashboard/internal/stats"
)

func TestPiGPT63AstraFallback(t *testing.T) {
	ctx := context.Background()
	src := New(Options{})
	pricing := src.loadPricing(ctx)
	const model = "gpt-6.3-astra"
	const provider = "openai-codex"
	tokens := stats.TokenStats{Input: 1000, Output: 50, Reasoning: 25, Cache: stats.CacheStats{Read: 2000, Write: 300}}
	for id, kind := range map[string]source.PricingResolutionKind{
		model: source.PricingResolutionExact, "openai/" + model: source.PricingResolutionNativeAlias,
	} {
		resolved := src.ResolvePricing(ctx, provider, id)
		if resolved.Kind != kind || resolved.TargetModelID != model {
			t.Errorf("ResolvePricing(%q) = %+v, want %s to %s", id, resolved, kind, model)
		}
		got := computeCost(provider, id, tokens, embeddedCost{}, pricing)
		if got.Status != stats.CostEstimatedAPIEquivalent || math.Abs(got.Cost-0.0148) > 1e-9 {
			t.Errorf("fallback cost(%q) = %+v, want $0.0148 API-equivalent", id, got)
		}
	}
}

// The Pi fallback prices current Claude models at Anthropic's first-party
// rates, including 5m and 1h cache writes. Haiku 5.5 carries only its
// short-prompt rates because this catalog has no long-context tier.
func TestPiClaudeFallbackUsesCurrentAnthropicRates(t *testing.T) {
	ctx := context.Background()
	src := New(Options{})
	pricing := src.loadPricing(ctx)
	const provider = "anthropic"
	tokens := stats.TokenStats{
		Input: 1_000_000, Output: 1_000_000,
		Cache: stats.CacheStats{Read: 1_000_000, Write: 2_000_000},
	}
	embedded := embeddedCost{CacheWrite1h: 1_000_000}

	tests := []struct {
		model    string
		wantCost float64
	}{
		{model: "claude-fable-5-2", wantCost: 74.2},
		{model: "claude-mythos-5-2", wantCost: 74.2},
		{model: "claude-opus-5-6", wantCost: 37.2},
		{model: "claude-opus-5-5", wantCost: 37.2},
		{model: "claude-sonnet-5-6", wantCost: 18.6},
		{model: "claude-sonnet-5-5", wantCost: 18.6},
		{model: "claude-haiku-5-5", wantCost: 0.935},
	}
	for _, tt := range tests {
		t.Run(tt.model, func(t *testing.T) {
			for id, kind := range map[string]source.PricingResolutionKind{
				tt.model: source.PricingResolutionExact, "anthropic/" + tt.model: source.PricingResolutionNativeAlias,
			} {
				resolved := src.ResolvePricing(ctx, provider, id)
				if resolved.Kind != kind || resolved.TargetModelID != tt.model {
					t.Errorf("ResolvePricing(%q) = %+v, want %s to %s", id, resolved, kind, tt.model)
				}
				got := computeCost(provider, id, tokens, embedded, pricing)
				if got.Status != stats.CostComputed || math.Abs(got.Cost-tt.wantCost) > 1e-9 {
					t.Errorf("fallback cost(%q) = %+v, want computed $%.4f", id, got, tt.wantCost)
				}
			}
		})
	}
}

func TestPiCostPrecedenceAndMultiProviderAliases(t *testing.T) {
	t.Setenv(config.EnvPiSessionDir, "")
	session := strings.Join([]string{
		`{"type":"session","version":3,"id":"cost-sess","timestamp":"2026-12-09T10:00:00.000Z","cwd":"/work/costproj"}`,
		// 1. Provider-reported cost (OpenRouter)
		`{"type":"message","id":"a1","parentId":null,"timestamp":"2026-12-09T10:00:01.000Z","message":{"role":"assistant","provider":"openrouter","model":"custom-reported","stopReason":"stop","timestamp":1796810401000,"content":[{"type":"text","text":"r"}],"usage":{"input":1000,"output":500,"cacheRead":0,"cacheWrite":0,"totalTokens":1500,"cost":{"total":0.1234,"totalFromProvider":true}}}}`,
		// 2. Embedded cost on subscription provider (openai-codex -> estimated_api_equivalent)
		`{"type":"message","id":"a2","parentId":"a1","timestamp":"2026-12-09T10:00:02.000Z","message":{"role":"assistant","provider":"openai-codex","model":"gpt-6.2-sol","stopReason":"stop","timestamp":1796810402000,"content":[{"type":"text","text":"s"}],"usage":{"input":1000,"output":500,"cacheRead":0,"cacheWrite":0,"totalTokens":1500,"cost":{"total":0.007,"totalFromProvider":false}}}}`,
		// 3. Embedded cost on API provider (anthropic -> computed)
		`{"type":"message","id":"a3","parentId":"a2","timestamp":"2026-12-09T10:00:03.000Z","message":{"role":"assistant","provider":"anthropic","model":"claude-sonnet-5-5","stopReason":"stop","timestamp":1796810403000,"content":[{"type":"text","text":"c"}],"usage":{"input":1000,"output":500,"cacheRead":0,"cacheWrite":0,"totalTokens":1500,"cost":{"total":0.0105,"totalFromProvider":false}}}}`,
		// 4. Embedded cost == 0 on model in bundled snapshot -> fallback computed
		`{"type":"message","id":"a4","parentId":"a3","timestamp":"2026-12-09T10:00:04.000Z","message":{"role":"assistant","provider":"google","model":"gemini-4-neon","stopReason":"stop","timestamp":1796810404000,"content":[{"type":"text","text":"f"}],"usage":{"input":1000000,"output":1000000,"cacheRead":0,"cacheWrite":0,"totalTokens":2000000,"cost":{"total":0,"totalFromProvider":false}}}}`,
		// 5. Embedded cost == 0 on unknown local/custom model -> missing (until aliased)
		`{"type":"message","id":"a5","parentId":"a4","timestamp":"2026-12-09T10:00:05.000Z","message":{"role":"assistant","provider":"custom-vllm","model":"my-local-model","stopReason":"stop","timestamp":1796810405000,"content":[{"type":"text","text":"m"}],"usage":{"input":1000000,"output":1000000,"cacheRead":0,"cacheWrite":0,"totalTokens":2000000,"cost":{"total":0,"totalFromProvider":false}}}}`,
	}, "\n") + "\n"

	home := writePiFixture(t, map[string]string{
		"sessions/--work-costproj--/2026-12-09T10-00-00-000Z_cost-sess.jsonl": session,
	})

	ctx := context.Background()
	aliasStore, err := pricingalias.Open(ctx, filepath.Join(t.TempDir(), "settings.sqlite"))
	if err != nil {
		t.Fatalf("open alias store: %v", err)
	}
	defer aliasStore.Close()

	catalogIndex := source.NewCatalogIndex()
	reg := source.NewRegistry(source.SourcePi)
	claudeSrc := claudecode.New(claudecode.Options{ClaudeHome: filepath.Join(t.TempDir(), "missing-claude")})
	piSrc := New(Options{
		PiHome:         home,
		PricingAliases: aliasStore,
		PricingRates:   catalogIndex,
	})
	if err := reg.Register(piSrc); err != nil {
		t.Fatal(err)
	}
	if err := reg.RegisterWithInfo(claudeSrc, claudeSrc.Info(ctx)); err != nil {
		t.Fatal(err)
	}
	catalogIndex.Bind(reg)

	// BasePricingCatalog must be non-empty so Pricing Aliases UI/API is enabled.
	baseCat := piSrc.BasePricingCatalog(ctx)
	if baseCat.SourceID != source.SourcePi || len(baseCat.Models) == 0 {
		t.Fatalf("unexpected base pricing catalog: %+v", baseCat)
	}

	// Verify initial per-message cost statuses before aliases.
	checkMsg := func(id string, wantStatus stats.CostStatus, wantCost float64) {
		t.Helper()
		detail, err := piSrc.MessageByID(ctx, id)
		if err != nil || detail == nil {
			t.Fatalf("MessageByID(%s): %v", id, err)
		}
		if detail.CostStatus != wantStatus {
			t.Errorf("%s CostStatus = %q, want %q", id, detail.CostStatus, wantStatus)
		}
		if math.Abs(detail.Cost-wantCost) > 1e-6 {
			t.Errorf("%s Cost = %.6f, want %.6f", id, detail.Cost, wantCost)
		}
	}
	checkMsg("pi:cost-sess:a:a1", stats.CostReported, 0.1234)
	checkMsg("pi:cost-sess:a:a2", stats.CostEstimatedAPIEquivalent, 0.007)
	checkMsg("pi:cost-sess:a:a3", stats.CostComputed, 0.0105)
	// gemini-4-neon bundled rate: input 3/M + output 15/M = $18.00
	checkMsg("pi:cost-sess:a:a4", stats.CostComputed, 18.0)
	checkMsg("pi:cost-sess:a:a5", stats.CostMissing, 0.0)

	// ResolvePricing must echo back the caller's providerID for multi-provider alias support.
	res := piSrc.ResolvePricing(ctx, "custom-vllm", "my-local-model")
	if res.ProviderID != "custom-vllm" || res.Kind != source.PricingResolutionUnknown {
		t.Fatalf("ResolvePricing(custom-vllm) = %+v", res)
	}

	// Create a cross-source pricing alias targeting Claude Code's claude-opus-5-5 (4/M in, 20/M out -> $24.00)
	// AND override the provider-reported a1 via same-source alias (gemini-3.5-flash-lite: 0.3/M in, 2.5/M out).
	if _, err := aliasStore.Upsert(ctx, pricingalias.Alias{
		SourceID:       source.SourcePi,
		ProviderID:     "custom-vllm",
		ModelID:        "my-local-model",
		TargetSourceID: source.SourceClaudeCode,
		TargetModelID:  "claude-opus-5-5",
	}); err != nil {
		t.Fatalf("upsert cross-source alias: %v", err)
	}
	if _, err := aliasStore.Upsert(ctx, pricingalias.Alias{
		SourceID:       source.SourcePi,
		ProviderID:     "openrouter",
		ModelID:        "custom-reported",
		TargetSourceID: source.SourcePi,
		TargetModelID:  "gemini-3.5-flash-lite",
	}); err != nil {
		t.Fatalf("upsert override alias: %v", err)
	}
	piSrc.Invalidate()

	// Cross-source alias prices my-local-model using Claude Code's catalog.
	checkMsg("pi:cost-sess:a:a5", stats.CostComputed, 24.0)
	// User alias overrides provider-reported a1: 1000*0.3/1e6 + 500*2.5/1e6 = 0.00155.
	checkMsg("pi:cost-sess:a:a1", stats.CostComputed, 0.00155)

	resolvedAlias := piSrc.ResolvePricing(ctx, "custom-vllm", "my-local-model")
	if resolvedAlias.Kind != source.PricingResolutionUserAlias || resolvedAlias.TargetSourceID != source.SourceClaudeCode {
		t.Fatalf("ResolvePricing after cross-source alias = %+v", resolvedAlias)
	}
	if !strings.Contains(piSrc.Info(ctx).CostPolicy.PricingSnapshotID, "+aliases-") {
		t.Fatalf("expected alias revision folded into PricingSnapshotID, got %q", piSrc.Info(ctx).CostPolicy.PricingSnapshotID)
	}
}
