package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"opencode-dashboard/internal/config"
	"opencode-dashboard/internal/pricingalias"
	"opencode-dashboard/internal/source"
	"opencode-dashboard/internal/stats"
)

func TestParseSourceSelectionAcceptsPi(t *testing.T) {
	got, err := parseSourceSelection(" pi ")
	if err != nil {
		t.Fatalf("parseSourceSelection(pi): %v", err)
	}
	if got != source.SourcePi {
		t.Fatalf("parseSourceSelection(pi) = %q, want %q", got, source.SourcePi)
	}
	_, err = parseSourceSelection("pi_typo")
	if err == nil || !strings.Contains(err.Error(), "pi") {
		t.Fatalf("invalid source error = %v, want supported list to mention pi", err)
	}
}

func TestBuildWebRegistryRegistersPiAsStartupSource(t *testing.T) {
	t.Setenv(config.EnvPiSessionDir, "")
	piHome := writeMainPiFixture(t)
	missingRoot := t.TempDir()
	registry, err := buildWebRegistry(
		nil,
		nil,
		dbSelection{Path: filepath.Join(missingRoot, "missing-opencode.db"), Source: "test missing OpenCode"},
		source.SourcePi,
		config.PathSelection{Path: filepath.Join(missingRoot, "missing-claude"), Source: "test missing Claude"},
		"",
		config.PathSelection{Path: filepath.Join(missingRoot, "missing-codex"), Source: "test missing Codex"},
		"",
		extraRegistrySelection{pi: &piRegistrySelection{
			selection:    config.PathSelection{Path: piHome, Source: "test Pi fixture"},
			explicitHome: piHome,
		}},
	)
	if err != nil {
		t.Fatalf("buildWebRegistry(): %v", err)
	}
	defer registry.Close()

	infos := registry.List(context.Background())
	byID := make(map[source.SourceID]source.SourceInfo, len(infos))
	for _, info := range infos {
		byID[info.ID] = info
	}
	piInfo, ok := byID[source.SourcePi]
	if !ok {
		t.Fatalf("registry missing Pi: %#v", infos)
	}
	if !piInfo.Available || !piInfo.Selected {
		t.Errorf("Pi info = %#v, want available selected startup source", piInfo)
	}
	if piInfo.Path != piHome || piInfo.PathSource != "test Pi fixture" {
		t.Errorf("Pi path metadata = %q/%q", piInfo.Path, piInfo.PathSource)
	}

	selected, err := registry.Resolve(string(source.SourcePi))
	if err != nil {
		t.Fatalf("Resolve(pi): %v", err)
	}
	overview, err := selected.Overview(context.Background(), stats.PeriodQuery{Period: "all"})
	if err != nil {
		t.Fatalf("Pi Overview(all): %v", err)
	}
	if overview.SourceID != string(source.SourcePi) || overview.Sessions != 1 || overview.Messages != 2 || overview.Requests != 1 {
		t.Errorf("Pi overview = %#v, want 1 session, 2 messages, 1 request", overview)
	}
}

func TestBuildConfiguredRegistryAlignsAllKnownIDsIncludingPi(t *testing.T) {
	t.Setenv(config.EnvPiSessionDir, "")
	ctx := context.Background()
	root := t.TempDir()
	piHome := writeMainPiFixture(t)
	settings, err := pricingalias.Open(ctx, filepath.Join(root, "settings.sqlite"))
	if err != nil {
		t.Fatalf("open settings: %v", err)
	}
	defer settings.Close()

	rates := source.NewCatalogIndex()
	reg, err := buildWebRegistry(
		nil,
		nil,
		dbSelection{Path: filepath.Join(root, "missing-opencode.db"), Source: "test"},
		source.SourcePi,
		config.PathSelection{Path: filepath.Join(root, "missing-claude"), Source: "test"},
		"",
		config.PathSelection{Path: filepath.Join(root, "missing-codex"), Source: "test"},
		"",
		extraRegistrySelection{
			kimi:           &homeRegistrySelection{selection: config.PathSelection{Path: filepath.Join(root, "missing-kimi"), Source: "test"}},
			qwen:           &homeRegistrySelection{selection: config.PathSelection{Path: filepath.Join(root, "missing-qwen"), Source: "test"}},
			antigravity:    &homeRegistrySelection{selection: config.PathSelection{Path: filepath.Join(root, "missing-ag"), Source: "test"}},
			pi:             &piRegistrySelection{selection: config.PathSelection{Path: piHome, Source: "--pi-home"}, explicitHome: piHome},
			preferences:    settings,
			pricingAliases: settings,
			pricingRates:   rates,
		},
	)
	if err != nil {
		t.Fatalf("buildConfiguredRegistry: %v", err)
	}
	defer reg.Close()

	infos := reg.List(ctx)
	known := source.KnownIDs()
	if len(infos) != len(known) {
		t.Fatalf("registered source count = %d, want %d (%v)", len(infos), len(known), known)
	}
	last := infos[len(infos)-1]
	if last.ID != source.SourcePi || last.Label != "Pi" || !last.Available || !last.Enabled {
		t.Fatalf("unexpected Pi registration: %+v", last)
	}
}

func TestBuildWebRegistryKeepsConfiguredUnavailablePiVisible(t *testing.T) {
	t.Setenv(config.EnvPiSessionDir, "")
	root := t.TempDir()
	missingPi := filepath.Join(root, "missing-pi")
	registry, err := buildWebRegistry(
		nil,
		nil,
		dbSelection{Path: filepath.Join(root, "missing-opencode.db"), Source: "test"},
		source.SourceOpenCode,
		config.PathSelection{Path: filepath.Join(root, "missing-claude"), Source: "test"},
		"",
		config.PathSelection{Path: filepath.Join(root, "missing-codex"), Source: "test"},
		"",
		extraRegistrySelection{pi: &piRegistrySelection{
			selection:    config.PathSelection{Path: missingPi, Source: "--pi-home"},
			explicitHome: missingPi,
		}},
	)
	if err != nil {
		t.Fatalf("buildWebRegistry(): %v", err)
	}
	defer registry.Close()

	var piInfo source.SourceInfo
	for _, info := range registry.List(context.Background()) {
		if info.ID == source.SourcePi {
			piInfo = info
			break
		}
	}
	if piInfo.ID != source.SourcePi || piInfo.Available {
		t.Fatalf("configured unavailable Pi info = %#v", piInfo)
	}
	if piInfo.Path != missingPi || piInfo.PathSource != "--pi-home" {
		t.Errorf("configured unavailable Pi path = %q/%q", piInfo.Path, piInfo.PathSource)
	}
	if !strings.Contains(strings.ToLower(piInfo.Diagnostics.Reason), "not found") {
		t.Errorf("configured unavailable Pi diagnostics = %#v", piInfo.Diagnostics)
	}
}

func writeMainPiFixture(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	dir := filepath.Join(home, "sessions", "--work-mainpi--")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := strings.Join([]string{
		`{"type":"session","version":3,"id":"pi-main-1","timestamp":"2026-12-09T10:00:00.000Z","cwd":"/work/mainpi"}`,
		`{"type":"message","id":"u1","parentId":null,"timestamp":"2026-12-09T10:00:01.000Z","message":{"role":"user","content":"Hello Pi","timestamp":1796810401000}}`,
		`{"type":"message","id":"a1","parentId":"u1","timestamp":"2026-12-09T10:00:02.000Z","message":{"role":"assistant","provider":"openai-codex","model":"gpt-6.2-sol","stopReason":"stop","timestamp":1796810402000,"content":[{"type":"text","text":"Hi!"}],"usage":{"input":100,"output":30,"reasoning":10,"cacheRead":200,"cacheWrite":0,"totalTokens":330,"cost":{"total":0.0005,"totalFromProvider":false}}}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(dir, "2026-12-09T10-00-00-000Z_pi-main-1.jsonl"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return home
}
