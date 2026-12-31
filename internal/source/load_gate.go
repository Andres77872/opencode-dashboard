package source

import (
	"context"
	"sync"
)

// LoadGate coalesces concurrent snapshot misses. Waiters recheck coverage,
// generation and freshness after admission, and can outlive a cancelled loader.
type LoadGate struct {
	once sync.Once
	busy chan struct{}
}

func (g *LoadGate) Acquire(ctx context.Context) error {
	g.once.Do(func() { g.busy = make(chan struct{}, 1) })
	select {
	case g.busy <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (g *LoadGate) Release() { <-g.busy }
