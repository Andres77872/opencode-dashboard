// Package tui is the terminal dashboard: a lean monitoring view over the same
// data layer the web API serves. It reads usage through source.Registry and
// provider quotas through the service behind GET /api/v1/quotas; it has no
// data path of its own. Drill-downs and audit views live in the web dashboard.
package tui

import (
	"context"

	tea "charm.land/bubbletea/v2"

	"opencode-dashboard/internal/quota"
	"opencode-dashboard/internal/source"
)

// QuotaProvider reports provider subscription quotas. *quota.Service — the
// service that answers GET /api/v1/quotas — satisfies it, so the TUI and the
// web dashboard always show the same quota state.
type QuotaProvider interface {
	Quotas(ctx context.Context) quota.Response
}

// IndexProgress lists sources awaiting a usable cache. Each snapshot owns
// its Pending slice so in-flight queries can retain it across UI updates.
type IndexProgress struct {
	Pending     []source.SourceID
	Current     source.SourceID
	Done, Total int64
}

type Options struct {
	Version string
	// IndexProgress is optional. With no cache, read sources directly.
	IndexProgress func() IndexProgress
	// Quotas feeds the Quotas tab and the Overview quota strip. Nil leaves
	// both reporting that quotas are unavailable.
	Quotas QuotaProvider
}

func Run(reg *source.Registry, opts Options) error {
	// Bubble Tea v2 drives rendering through its cell-based "cursed renderer",
	// which redraws only the cells that changed each frame. That keeps the alt
	// screen flicker-free and avoids the frame-smearing of naive full redraws.
	program := tea.NewProgram(newModel(reg, reg.StartupID(), opts))
	_, err := program.Run()
	return err
}
