package cache

import (
	"context"
	"time"

	"opencode-dashboard/internal/source"
)

// Journal entries are disposable source units, not historical rows. They
// are keyed separately from staged batches, so opening a v10 cache requires
// no structural change. A rebuild also discards these opportunistic reads.
const (
	journalRun        = "recent-jsonl"
	journalRetention  = 72 * time.Hour
	journalDiskBudget = 128 << 20 // compressed bytes per source
	journalFileLimit  = 1024
)

func (s *Store) LoadJournal(ctx context.Context, id source.SourceID, key string) []byte {
	var data []byte
	if err := s.db.QueryRowContext(ctx, `SELECT payload FROM source_units
 WHERE source_id=? AND unit_key=? AND run_key=? AND CAST(signature AS INTEGER)>=?`,
		string(id), "recent:"+key, journalRun, time.Now().Add(-journalRetention).Unix()).Scan(&data); err != nil {
		return nil
	}
	return data
}

func (s *Store) SaveJournal(ctx context.Context, id source.SourceID, key string, data []byte) {
	// A reader should never queue behind an ongoing historical consolidation.
	select {
	case s.writeSem <- struct{}{}:
		defer s.endWrite()
	default:
		return
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return
	}
	defer rollback(tx)
	now := time.Now()
	_, err = tx.ExecContext(ctx, `INSERT OR REPLACE INTO source_units
 (source_id,run_key,unit_key,signature,identities,payload) VALUES(?,?,?,?,x'',?)`,
		string(id), journalRun, "recent:"+key, now.Unix(), data)
	if err != nil {
		return
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM source_units WHERE rowid IN (
 SELECT rid FROM (
 SELECT rowid AS rid, CAST(signature AS INTEGER) AS saved,
 row_number() OVER (ORDER BY rowid DESC) AS position,
 sum(length(payload)) OVER (ORDER BY rowid DESC) AS used
 FROM source_units WHERE source_id=? AND run_key=?
 ) WHERE used>? OR position>? OR saved<?
 )`, string(id), journalRun, journalDiskBudget, journalFileLimit, now.Add(-journalRetention).Unix())
	if err == nil {
		_ = tx.Commit()
	}
}
