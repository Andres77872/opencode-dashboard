package cache

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"opencode-dashboard/internal/source"
	"opencode-dashboard/internal/source/claudecode"
	"opencode-dashboard/internal/source/codex"
	"opencode-dashboard/internal/stats"
)

// Use the readers' existing on-disk contract fixtures. The reference export
// takes the complete snapshot path, independently of planning and staging.
func TestInterruptedBatchPublication(t *testing.T) {
	for _, src := range []source.Source{
		claudecode.New(claudecode.Options{ClaudeHome: filepath.Join("..", "source", "claudecode", "testdata", "valid_home")}),
		codex.New(codex.Options{CodexHome: filepath.Join("..", "source", "codex", "testdata", "valid_home")}),
	} {
		ctx := context.Background()
		info := src.Info(ctx)
		id := string(info.ID)
		t.Run(id, func(t *testing.T) {
			data, err := src.(source.ConsolidationSource).ConsolidationData(ctx, stats.PeriodQuery{Period: "all"})
			if err != nil || len(data.Messages) == 0 {
				t.Fatalf("full snapshot: %v, %d messages", err, len(data.Messages))
			}
			var last time.Time
			for _, row := range data.Messages {
				last = maxTime(last, row.Entry.TimeCreated)
			}
			cutoff := last.Truncate(time.Hour).Add(time.Hour)
			path := filepath.Join(t.TempDir(), "usage.db")
			store, err := Open(ctx, path)
			if err != nil {
				t.Fatal(err)
			}
			interrupted, cancel := context.WithCancel(ctx)
			defer cancel()
			var scanned SyncProgress
			_, err = store.SyncSourceWithOptions(interrupted, src, SyncOptions{Cutoff: cutoff, Progress: func(p SyncProgress) {
				if p.Phase == "batches" && p.Done > 0 {
					scanned = p
					cancel()
				}
			}})
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("interrupted sync: %v", err)
			}
			if scanned.BytesRead == 0 || scanned.Messages == 0 {
				t.Fatalf("first scan did not expose the work done before publication: %+v", scanned)
			}
			if got := queryInt(t, store.db, `SELECT COUNT(*) FROM message_index`); got != 0 {
				t.Fatal("unpublished messages visible")
			}
			if err = store.Close(); err != nil {
				t.Fatal(err)
			}

			store, err = Open(ctx, path)
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			prepared, err := store.prepareBatches(ctx, src.(source.BatchSource), info, syncWindow{Cutoff: cutoff}, func(SyncProgress) {})
			if err != nil {
				t.Fatal(err)
			}
			if len(prepared.parts) == 0 || !prepared.parts[0].reused {
				t.Fatal("completed unit was not resumed")
			}
			var writes []SyncProgress
			var summaries bool
			report, err := store.SyncSourceWithOptions(ctx, src, SyncOptions{Cutoff: cutoff, Progress: func(p SyncProgress) {
				switch p.Phase {
				case "write":
					writes = append(writes, p)
				case "summaries":
					summaries = true
				}
			}})
			if err != nil {
				t.Fatal(err)
			}
			if got := queryInt(t, store.db, `SELECT COUNT(*) FROM source_units WHERE payload IS NOT NULL`); got != 0 {
				t.Fatal("staged payload retained after publish")
			}
			pq := stats.PeriodQuery{Period: "all"}
			got, err := store.Messages(ctx, id, pq, 1, len(data.Messages)+1, syncSort)
			if err != nil {
				t.Fatal(err)
			}
			want := make(map[string]stats.MessageEntry)
			var tools, requests int
			for _, row := range data.Messages {
				want[row.Entry.ID] = row.Entry
				tools += len(row.Tools)
				if row.Entry.Role == "assistant" {
					requests++
				}
			}
			if len(got.Messages) != len(want) {
				t.Fatalf("messages %d, want %d", len(got.Messages), len(want))
			}
			for _, entry := range got.Messages {
				expected, ok := want[entry.ID]
				if !ok || entry.SessionID != expected.SessionID || entry.Cost != expected.Cost || !reflect.DeepEqual(entry.CostProvenance, expected.CostProvenance) {
					t.Fatal("message identity, cost or provenance differs after resume")
				}
			}
			if n := queryInt(t, store.db, `SELECT COUNT(*) FROM tool_index`); int(n) != tools {
				t.Fatalf("tool count %d, want %d", n, tools)
			}
			// Progress counts inputs. The completed source must agree with
			// Overview even when several inputs update the same message ID.
			if len(writes) < 2 || writes[0].Done != 0 || writes[0].Total != int64(len(data.Messages)) || !summaries {
				t.Fatalf("write progress = %+v, summaries = %v", writes, summaries)
			}
			final := writes[len(writes)-1]
			if final.Done != final.Total || final.Requests != requests || final.Tools != tools {
				t.Fatalf("incomplete write progress: %+v", final)
			}
			overview, err := store.Overview(ctx, id, pq)
			if err != nil {
				t.Fatal(err)
			}
			if int64(report.Messages) != overview.Messages || int64(report.Requests) != overview.Requests || report.Tools != tools {
				t.Fatalf("report %+v, want %d messages, %d requests and %d tools", report, overview.Messages, overview.Requests, tools)
			}
		})
	}
}
