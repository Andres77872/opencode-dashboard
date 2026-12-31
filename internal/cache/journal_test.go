package cache

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"

	"opencode-dashboard/internal/source"
	"opencode-dashboard/internal/source/claudecode"
	"opencode-dashboard/internal/source/codex"
	"opencode-dashboard/internal/stats"
)

// Both transcripts are existing provider contract fixtures. The unoptimized
// bounded reader supplies the oracle for every message and tool detail.
func TestJournalRestartAndAppend(t *testing.T) {
	cases := []struct {
		name, rel string
		private   []string
		open      func(string, source.JournalStore) source.Source
	}{
		{"claudecode", "projects/-home-andres-projects-tools/tools-session.jsonl",
			[]string{"Read the config file.", "tool-result-secret-token", "/home/andres/projects/tools"},
			func(home string, j source.JournalStore) source.Source {
				return claudecode.New(claudecode.Options{ClaudeHome: home, Journal: j})
			}},
		{"codex", "sessions/2026/01/02/rollout-2026-01-02T03-04-05Z-synthetic-session.jsonl",
			[]string{"[REDACTED_USER_MESSAGE_PART_1]", "[REDACTED_PATH]/synthetic-project"},
			func(home string, j source.JournalStore) source.Source {
				return codex.New(codex.Options{CodexHome: home, Journal: j})
			}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			raw, err := os.ReadFile(filepath.Join("..", "source", tc.name, "testdata", "valid_home", tc.rel))
			if err != nil {
				t.Fatal(err)
			}
			home := t.TempDir()
			file := filepath.Join(home, tc.rel)
			if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
				t.Fatal(err)
			}
			// Stop in the middle of the final record, after previously complete
			// lines. A tool result or a usage event may complete a prior message.
			cut := bytes.LastIndexByte(bytes.TrimRight(raw, "\n"), '\n') + 1
			cut += (len(raw) - cut) / 2
			if err := os.WriteFile(file, raw[:cut], 0600); err != nil {
				t.Fatal(err)
			}
			db := filepath.Join(t.TempDir(), "usage.db")
			store, err := Open(ctx, db)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = store.Close() }()
			read := func(src source.Source) stats.MessageList {
				t.Helper()
				list, err := src.Messages(ctx, stats.PeriodQuery{FromTime: time.Unix(1, 0)}, 1, 100, stats.DefaultMessageSort())
				if err != nil || list.Total == 0 {
					t.Fatalf("messages: %v (%d)", err, list.Total)
				}
				return list
			}
			compare := func(ref, got source.Source) {
				t.Helper()
				expected, actual := read(ref), read(got)
				if !reflect.DeepEqual(expected, actual) {
					t.Fatal("message metadata or titles differ")
				}
				for _, m := range expected.Messages {
					a, err := ref.MessageByID(ctx, m.ID)
					if err != nil || a == nil {
						t.Fatalf("reference detail: %v", err)
					}
					b, err := got.MessageByID(ctx, m.ID)
					if err != nil || !reflect.DeepEqual(a, b) {
						t.Fatalf("message detail differs: %v", err)
					}
				}
			}
			before, live := tc.open(home, nil), tc.open(home, store)
			compare(before, live)
			if queryInt(t, store.db, `SELECT count(*) FROM source_units WHERE run_key='recent-jsonl'`) != 1 {
				t.Fatal("missing prefix")
			}
			f, err := os.OpenFile(file, os.O_WRONLY|os.O_APPEND, 0600)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = f.Write(raw[cut:]); err != nil {
				t.Fatal(err)
			}
			if err = f.Close(); err != nil {
				t.Fatal(err)
			}
			// Detail must see the same state as the retained list during its TTL.
			compare(before, live)
			if err = store.Close(); err != nil {
				t.Fatal(err)
			}
			store, err = Open(ctx, db)
			if err != nil {
				t.Fatal(err)
			}
			compare(tc.open(home, nil), tc.open(home, store))
			compare(tc.open(home, nil), tc.open(home, store))
			var blob []byte
			if err := store.db.QueryRow(`SELECT payload FROM source_units WHERE run_key='recent-jsonl'`).Scan(&blob); err != nil {
				t.Fatal(err)
			}
			decoder, err := zstd.NewReader(nil)
			if err != nil {
				t.Fatal(err)
			}
			defer decoder.Close()
			metadata, err := decoder.DecodeAll(blob, nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, needle := range append(tc.private, home) {
				if bytes.Contains(metadata, []byte(needle)) {
					t.Fatal("display data persisted in journal")
				}
			}
			// Recovery must read the file if a saved projection cannot be decoded.
			if _, err = store.db.Exec(`UPDATE source_units SET payload=x'' WHERE run_key='recent-jsonl'`); err != nil {
				t.Fatal(err)
			}
			compare(tc.open(home, nil), tc.open(home, store))
			// A historical rebuild on an empty database primes recent files as a byproduct,
			// so a first dashboard visit need not scan those files a second time.
			seeded := newTestStore(t)
			if _, err := seeded.SyncSourceWithOptions(ctx, tc.open(home, seeded), SyncOptions{Mode: SyncModeRebuild, Cutoff: DefaultSafeCutoff(time.Now())}); err != nil {
				t.Fatal(err)
			}
			if n := queryInt(t, seeded.db, `SELECT COUNT(*) FROM source_units WHERE run_key='recent-jsonl' AND length(payload)>0`); n != 1 {
				t.Fatalf("cold rebuild left %d projections, want 1", n)
			}
			compare(tc.open(home, nil), tc.open(home, seeded))
		})
	}
}

// Exercise the byte cursor itself with the same Claude tool transcript,
// including an unterminated final record, replacement and truncation.
func TestJournalReadsOnlyCompletePrefix(t *testing.T) {
	ctx := context.Background()
	data, err := os.ReadFile(filepath.Join("..", "source", "claudecode", "testdata", "valid_home", "projects", "-home-andres-projects-tools", "tools-session.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	first := bytes.IndexByte(data, '\n') + 1
	file := filepath.Join(t.TempDir(), "tools-session.jsonl")
	store := newTestStore(t)
	read := func(wantOffset int64) {
		t.Helper()
		var log source.Journal[int]
		st, err := os.Stat(file)
		if err != nil {
			t.Fatal(err)
		}
		got, err := log.Read(ctx, store, source.SourceClaudeCode, file, st.Size(), st.ModTime(), 0,
			func(ref source.LineRef, line string) (int, bool, bool, bool) { return ref.Number, true, false, false })
		if err != nil {
			t.Fatal(err)
		}
		if got.Start != wantOffset || got.Bytes != st.Size()-wantOffset {
			t.Fatalf("read from %d (%d bytes), expected offset %d", got.Start, got.Bytes, wantOffset)
		}
		for i, n := range got.Records {
			if n != i+1 {
				t.Fatalf("line number %d, want %d", n, i+1)
			}
		}
	}
	if err := os.WriteFile(file, data[:first+1], 0600); err != nil {
		t.Fatal(err)
	}
	read(0)
	f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.Write(data[first+1:]); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	read(int64(first))
	read(int64(bytes.LastIndexByte(data, '\n') + 1))
	// A rotation may preserve both size and modification time.
	st, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	replacement := file + ".new"
	if err := os.WriteFile(replacement, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(replacement, st.ModTime(), st.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, file); err != nil {
		t.Fatal(err)
	}
	read(0)
	if err := os.Truncate(file, int64(first)); err != nil {
		t.Fatal(err)
	}
	read(0)
}
