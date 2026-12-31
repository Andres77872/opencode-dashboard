package source

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"time"

	"opencode-dashboard/internal/stats"
)

// BatchSource is optional. It plans a cold consolidation without retaining a
// snapshot of the entire history. A load may be retried and must be read-only.
type BatchSource interface {
	ConsolidationPlan(context.Context, stats.PeriodQuery) (BatchPlan, error)
}

type BatchPlan struct {
	// Published receives diagnostics only from the groups actually committed.
	Published func(SourceDiagnostics)
	// A transaction-bound plan must be consumed serially, then closed.
	Close func()
	Units []BatchUnit
	// Load returns all session identities encountered, including records that
	// only complete a tool call. If identities cross file groups the cache
	// joins those groups and calls Load again before publication.
	Load func(ctx context.Context, units []int) (ConsolidationData, []string, error)
}

type BatchUnit struct {
	Key, Signature string
	Bytes          int64
}

type batchReadKey struct{}
type byteCounter func(int)

// WithBatchReadProgress scopes byte counts to the initial history scan.
// Multiple readers can report concurrently. Only lengths leave the reader.
func WithBatchReadProgress(ctx context.Context, report func(int)) context.Context {
	return context.WithValue(ctx, batchReadKey{}, byteCounter(report))
}

// TrackBatchReads measures decoded transcript bytes, including compressed
// rollouts. Ordinary dashboard reads have no observer.
func TrackBatchReads(ctx context.Context, r io.Reader) io.Reader {
	if count, ok := ctx.Value(batchReadKey{}).(byteCounter); ok {
		return io.TeeReader(r, count)
	}
	return r
}

func (count byteCounter) Write(p []byte) (int, error) {
	count(len(p))
	return len(p), nil
}

// FileUnit identifies the exact inputs, including the representation (.zst
// versus plain) and root. Paths need not be written to the derived database.
func FileUnit[F any](files []F, stat func(F) (string, int64, time.Time)) BatchUnit {
	key, sig := sha256.New(), sha256.New()
	var size int64
	for _, file := range files {
		path, n, mtime := stat(file)
		fmt.Fprintf(key, "%q\n", path)
		fmt.Fprintf(sig, "%q %d %d\n", path, n, mtime.UnixNano())
		size += n
	}
	return BatchUnit{Key: fmt.Sprintf("%x", key.Sum(nil)), Signature: fmt.Sprintf("%x", sig.Sum(nil)), Bytes: size}
}

// Connected groups items sharing an identity, transitively. Preserve input
// order both within a component and at first encounter of each component.
func Connected[T any](items []T, identities func(T) []string) [][]T {
	owner := make(map[string]int)
	parents := make([]int, len(items))
	root := func(i int) int {
		for parents[i] != i {
			parents[i] = parents[parents[i]]
			i = parents[i]
		}
		return i
	}
	for i, item := range items {
		parents[i] = i
		for _, id := range identities(item) {
			if id == "" {
				continue
			}
			if j, ok := owner[id]; ok {
				parents[root(i)] = root(j)
			} else {
				owner[id] = i
			}
		}
	}
	index := make(map[int]int)
	var result [][]T
	for i, item := range items {
		r := root(i)
		j, ok := index[r]
		if !ok {
			j = len(result)
			index[r] = j
			result = append(result, nil)
		}
		result[j] = append(result[j], item)
	}
	return result
}

// FilePlan also allows the consumer to combine small independent units into
// one transaction. Loading the union goes through the same normalizer.
func FilePlan[F any](groups [][]F, stat func(F) (string, int64, time.Time), load func(context.Context, []F) (ConsolidationData, []string, error)) BatchPlan {
	plan := BatchPlan{Units: make([]BatchUnit, len(groups))}
	for i, files := range groups {
		plan.Units[i] = FileUnit(files, stat)
	}
	plan.Load = func(ctx context.Context, units []int) (ConsolidationData, []string, error) {
		var files []F
		for _, i := range units {
			files = append(files, groups[i]...)
		}
		return load(ctx, files)
	}
	return plan
}

// ProjectName retains the sort key without storing a transcript path.
type ProjectName struct {
	Name       string
	At         time.Time
	File, Line int
}

func (n ProjectName) Before(other ProjectName) bool {
	if n.At.Equal(other.At) {
		if n.File == other.File {
			return n.Line < other.Line
		}
		return n.File < other.File
	}
	return !n.At.IsZero() && (other.At.IsZero() || n.At.Before(other.At))
}
