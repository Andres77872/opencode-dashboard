package pi

import (
	"context"
	"os"
	"testing"

	"opencode-dashboard/internal/config"
	"opencode-dashboard/internal/stats"
)

func TestPiLiveHomeSmoke(t *testing.T) {
	if os.Getenv("OPENCODE_DASHBOARD_LIVE_SMOKE") != "1" {
		t.Skip("set OPENCODE_DASHBOARD_LIVE_SMOKE=1 to run against local ~/.pi/agent")
	}
	sel := config.ResolvePiHome("")
	src := New(Options{PiHome: sel.Path, PathSource: sel.Source})
	ctx := context.Background()
	info := src.Info(ctx)
	if !info.Available {
		t.Skipf("local Pi home unavailable: %+v", info.Diagnostics)
	}
	ov, err := src.Overview(ctx, stats.PeriodQuery{Period: "all"})
	if err != nil {
		t.Fatalf("Overview(all): %v", err)
	}
	if ov.Sessions == 0 || ov.Messages == 0 || ov.Requests == 0 {
		t.Fatalf("expected non-empty live Pi overview, got %+v", ov)
	}
	if _, err := src.Daily(ctx, stats.PeriodQuery{Period: "30d"}); err != nil {
		t.Fatalf("Daily(30d): %v", err)
	}
	if _, err := src.Models(ctx, stats.PeriodQuery{Period: "all"}); err != nil {
		t.Fatalf("Models(all): %v", err)
	}
	if _, err := src.Tools(ctx, stats.PeriodQuery{Period: "all"}); err != nil {
		t.Fatalf("Tools(all): %v", err)
	}
	if _, err := src.Projects(ctx, stats.PeriodQuery{Period: "all"}); err != nil {
		t.Fatalf("Projects(all): %v", err)
	}
	if _, err := src.Config(ctx); err != nil {
		t.Fatalf("Config(): %v", err)
	}
	t.Logf("Live Pi smoke OK: sessions=%d messages=%d requests=%d tokens=%+v cost=%.6f (%s) accounting=%+v",
		ov.Sessions, ov.Messages, ov.Requests, ov.Tokens, ov.Cost, ov.CostStatus, ov.RequestAccounting)
}
