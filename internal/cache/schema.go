package cache

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"os"
)

// schemaVersion is the version of the cache database's schema, stored in
// PRAGMA user_version. Bump it ONLY when schemaSQL changes (a table, column,
// or index is added, removed, or altered) — never for app releases or data-
// semantics changes (those bump dataVersion in store.go).
//
// The cache holds only data derived from the sources, so there are no in-place
// migrations: when Open finds a dashboard cache stamped with any other version
// — older or newer — it removes the database files and rebuilds the schema
// from scratch, and the normal consolidation flow re-collects everything in
// the background while reads fall back to the live sources.
//
// v9 appends time_created_ms to the session, message-by-session and
// message-by-project indexes so the read paths that already filter on those
// keys get their rows in the order they ask for. Each new index has the old one
// as its prefix, so no query that used the old form can plan worse.
//
// v8 persists unavailable-usage reasons and extends the hourly usage tables
// with their fixed reason partition. Older caches rebuild so the new totals
// can never silently treat unattributed missing usage as known zeroes.
//
// v10 adds resumable metadata batches, activity and tool rollups, and
// interns the complete message cost provenance independently of pricing.
const schemaVersion = 10

// schemaSQL is the complete current schema, applied in one transaction to a
// fresh (or just-rebuilt) database. It must always describe the exact shape
// this binary's queries expect; any edit here requires a schemaVersion bump.
const schemaSQL = `
CREATE TABLE IF NOT EXISTS source_state (
	source_id TEXT PRIMARY KEY,
	label TEXT NOT NULL,
	kind TEXT NOT NULL,
	path TEXT,
	path_source TEXT,
	available INTEGER NOT NULL DEFAULT 0,
	diagnostics_json TEXT,
	cost_policy_json TEXT,
	privacy_json TEXT,
	source_info_json TEXT NOT NULL,
	fingerprint TEXT NOT NULL,
	status TEXT NOT NULL,
	reason TEXT,
	last_synced_ms INTEGER NOT NULL,
	last_safe_cutoff_ms INTEGER NOT NULL DEFAULT 0,
	fresh_through_ms INTEGER NOT NULL DEFAULT 0,
	data_version INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS projects (
	source_id TEXT NOT NULL,
	project_id TEXT NOT NULL,
	project_name TEXT NOT NULL,
	worktree TEXT,
	PRIMARY KEY (source_id, project_id)
);

CREATE TABLE IF NOT EXISTS sessions (
	source_id TEXT NOT NULL,
	session_id TEXT NOT NULL,
	title TEXT NOT NULL,
	project_id TEXT,
	project_name TEXT,
	time_created_ms INTEGER NOT NULL,
	time_updated_ms INTEGER NOT NULL,
	message_count INTEGER NOT NULL DEFAULT 0,
	cost REAL NOT NULL DEFAULT 0,
	cost_status TEXT,
	cost_provenance_json TEXT,
	PRIMARY KEY (source_id, session_id)
);

CREATE TABLE IF NOT EXISTS cost_provenance (
	id INTEGER PRIMARY KEY,
	value TEXT NOT NULL UNIQUE
);

CREATE TABLE IF NOT EXISTS source_units (
	source_id TEXT NOT NULL,
	run_key TEXT NOT NULL,
	unit_key TEXT NOT NULL,
	signature TEXT NOT NULL,
	identities BLOB NOT NULL,
	payload BLOB,
	PRIMARY KEY (source_id, unit_key)
);

CREATE TABLE IF NOT EXISTS hourly_activity (
	source_id TEXT NOT NULL,
	bucket_start_ms INTEGER NOT NULL,
	session_id TEXT NOT NULL,
	project_id TEXT,
	role TEXT NOT NULL,
	processing_mode TEXT,
	cost_status TEXT,
	n INTEGER NOT NULL,
	cost REAL NOT NULL,
	input_tokens INTEGER NOT NULL,
	output_tokens INTEGER NOT NULL,
	reasoning_tokens INTEGER NOT NULL,
	cache_read_tokens INTEGER NOT NULL,
	cache_write_tokens INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_hourly_activity ON hourly_activity(source_id, bucket_start_ms);

CREATE TABLE IF NOT EXISTS hourly_tools (
	source_id TEXT NOT NULL,
	bucket_start_ms INTEGER NOT NULL,
	session_id TEXT NOT NULL,
	tool_name TEXT NOT NULL,
	status TEXT,
	n INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_hourly_tools ON hourly_tools(source_id, bucket_start_ms);

CREATE TABLE IF NOT EXISTS message_index (
	source_id TEXT NOT NULL,
	message_id TEXT NOT NULL,
	session_id TEXT NOT NULL,
	role TEXT NOT NULL,
	time_created_ms INTEGER NOT NULL,
	cost REAL NOT NULL DEFAULT 0,
	input_tokens INTEGER NOT NULL DEFAULT 0,
	output_tokens INTEGER NOT NULL DEFAULT 0,
	reasoning_tokens INTEGER NOT NULL DEFAULT 0,
	cache_read_tokens INTEGER NOT NULL DEFAULT 0,
	cache_write_tokens INTEGER NOT NULL DEFAULT 0,
	model_id TEXT,
	provider_id TEXT,
	agent TEXT,
	is_subagent INTEGER NOT NULL DEFAULT 0,
	folded_assistant_calls INTEGER NOT NULL DEFAULT 0,
	folded_tool_calls INTEGER NOT NULL DEFAULT 0,
	folded_token_updates INTEGER NOT NULL DEFAULT 0,
	cost_status TEXT,
	provenance_id INTEGER,
	project_id TEXT,
	service_tier TEXT,
	processing_mode TEXT,
	request_trace TEXT,
	usage_status TEXT,
	usage_unavailable_reason TEXT,
	model_input_tokens INTEGER NOT NULL DEFAULT 0,
	model_output_tokens INTEGER NOT NULL DEFAULT 0,
	model_reasoning_tokens INTEGER NOT NULL DEFAULT 0,
	model_cache_read_tokens INTEGER NOT NULL DEFAULT 0,
	model_cache_write_tokens INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (source_id, message_id)
);

CREATE TABLE IF NOT EXISTS tool_index (
	source_id TEXT NOT NULL,
	message_id TEXT NOT NULL,
	session_id TEXT NOT NULL,
	time_created_ms INTEGER NOT NULL,
	tool_name TEXT NOT NULL,
	status TEXT
);

CREATE TABLE IF NOT EXISTS hourly_usage (
	source_id TEXT NOT NULL,
	bucket_start_ms INTEGER NOT NULL,
	model_id TEXT NOT NULL,
	provider_id TEXT NOT NULL,
	role TEXT NOT NULL,
	messages INTEGER NOT NULL DEFAULT 0,
	requests INTEGER NOT NULL DEFAULT 0,
	usage_recorded INTEGER NOT NULL DEFAULT 0,
	usage_recovered INTEGER NOT NULL DEFAULT 0,
	usage_unavailable INTEGER NOT NULL DEFAULT 0,
	usage_unavailable_cancelled INTEGER NOT NULL DEFAULT 0,
	usage_unavailable_interrupted INTEGER NOT NULL DEFAULT 0,
	usage_unavailable_failed INTEGER NOT NULL DEFAULT 0,
	usage_unavailable_unknown INTEGER NOT NULL DEFAULT 0,
	trace_observed INTEGER NOT NULL DEFAULT 0,
	trace_inferred INTEGER NOT NULL DEFAULT 0,
	cost REAL NOT NULL DEFAULT 0,
	input_tokens INTEGER NOT NULL DEFAULT 0,
	output_tokens INTEGER NOT NULL DEFAULT 0,
	reasoning_tokens INTEGER NOT NULL DEFAULT 0,
	cache_read_tokens INTEGER NOT NULL DEFAULT 0,
	cache_write_tokens INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (source_id, bucket_start_ms, model_id, provider_id, role)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS overview_hourly (
	source_id TEXT NOT NULL,
	bucket_start_ms INTEGER NOT NULL,
	messages INTEGER NOT NULL DEFAULT 0,
	requests INTEGER NOT NULL DEFAULT 0,
	usage_recorded INTEGER NOT NULL DEFAULT 0,
	usage_recovered INTEGER NOT NULL DEFAULT 0,
	usage_unavailable INTEGER NOT NULL DEFAULT 0,
	usage_unavailable_cancelled INTEGER NOT NULL DEFAULT 0,
	usage_unavailable_interrupted INTEGER NOT NULL DEFAULT 0,
	usage_unavailable_failed INTEGER NOT NULL DEFAULT 0,
	usage_unavailable_unknown INTEGER NOT NULL DEFAULT 0,
	trace_observed INTEGER NOT NULL DEFAULT 0,
	trace_inferred INTEGER NOT NULL DEFAULT 0,
	cost REAL NOT NULL DEFAULT 0,
	input_tokens INTEGER NOT NULL DEFAULT 0,
	output_tokens INTEGER NOT NULL DEFAULT 0,
	reasoning_tokens INTEGER NOT NULL DEFAULT 0,
	cache_read_tokens INTEGER NOT NULL DEFAULT 0,
	cache_write_tokens INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (source_id, bucket_start_ms)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS overview_hourly_sessions (
	source_id TEXT NOT NULL,
	bucket_start_ms INTEGER NOT NULL,
	session_id TEXT NOT NULL,
	PRIMARY KEY (source_id, bucket_start_ms, session_id)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS overview_hourly_cost (
	source_id TEXT NOT NULL,
	bucket_start_ms INTEGER NOT NULL,
	cost_status TEXT NOT NULL,
	messages INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (source_id, bucket_start_ms, cost_status)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS hourly_model_sessions (
	source_id TEXT NOT NULL,
	bucket_start_ms INTEGER NOT NULL,
	model_id TEXT NOT NULL,
	provider_id TEXT NOT NULL,
	session_id TEXT NOT NULL,
	PRIMARY KEY (source_id, bucket_start_ms, model_id, provider_id, session_id)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS hourly_model_cost (
	source_id TEXT NOT NULL,
	bucket_start_ms INTEGER NOT NULL,
	model_id TEXT NOT NULL,
	provider_id TEXT NOT NULL,
	cost_status TEXT NOT NULL,
	messages INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (source_id, bucket_start_ms, model_id, provider_id, cost_status)
) WITHOUT ROWID;

-- Each of these trails time_created_ms so the reader that filters on the
-- leading keys also gets its rows ordered: SessionByID orders a session's
-- messages by time, ProjectByID bounds a project to a period window, and the
-- per-project session list pages in reverse creation order. Without the
-- trailing column SQLite sorts the match set into a temporary B-tree, or
-- ignores the index in favour of the time index and filters afterwards.
CREATE INDEX IF NOT EXISTS idx_message_index_source_time ON message_index(source_id, time_created_ms);
CREATE INDEX IF NOT EXISTS idx_message_index_source_session ON message_index(source_id, session_id, time_created_ms);
CREATE INDEX IF NOT EXISTS idx_message_index_source_project ON message_index(source_id, project_id, time_created_ms);
CREATE INDEX IF NOT EXISTS idx_message_index_source_processing_mode ON message_index(source_id, role, processing_mode, time_created_ms);
CREATE INDEX IF NOT EXISTS idx_sessions_source_project ON sessions(source_id, project_id, time_created_ms);
CREATE INDEX IF NOT EXISTS idx_tool_index_source_time ON tool_index(source_id, time_created_ms);
CREATE INDEX IF NOT EXISTS idx_tool_index_source_message ON tool_index(source_id, message_id);
`

// schemaState is what ensureSchemaVersion inspects before deciding between
// create-in-place, adopt, rebuild, and refuse.
type schemaState struct {
	version int
	tables  int
	isCache bool
}

// ensureSchemaVersion makes the database at path match schemaVersion exactly.
// An empty database gets the schema created in place. A dashboard cache
// stamped with any other version — older or newer — is removed and rebuilt
// from scratch (the returned handle replaces db, which is closed). A non-empty
// database that is not a dashboard cache is refused and never touched: the
// path is user-suppliable and this function must not destroy unrelated files.
func ensureSchemaVersion(ctx context.Context, db *sql.DB, path string) (*sql.DB, error) {
	state, err := inspectSchema(ctx, db)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	switch {
	case state.tables == 0:
		if err := createSchema(ctx, db); err != nil {
			_ = db.Close()
			return nil, err
		}
		return db, nil
	case state.version == schemaVersion && state.isCache:
		return db, nil
	case !state.isCache:
		_ = db.Close()
		return nil, fmt.Errorf("%s is not a dashboard cache database (no source_state table); refusing to rebuild it", path)
	}

	if err := db.Close(); err != nil {
		return nil, fmt.Errorf("close outdated cache database: %w", err)
	}
	slog.Default().Info("cache: database schema version does not match this binary; removing and rebuilding",
		"path", path, "have", state.version, "want", schemaVersion)
	for _, candidate := range []string{path, path + "-wal", path + "-shm"} {
		if err := os.Remove(candidate); err != nil && !os.IsNotExist(err) {
			return nil, fmt.Errorf("remove outdated cache database %q: %w", candidate, err)
		}
	}
	db, err = openDB(ctx, path)
	if err != nil {
		return nil, err
	}
	if err := createSchema(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

// inspectSchema reads the version stamp and table inventory in one immediate
// transaction so a concurrent opener sees a consistent snapshot.
func inspectSchema(ctx context.Context, db *sql.DB) (schemaState, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return schemaState{}, fmt.Errorf("begin cache schema inspection: %w", err)
	}
	defer rollback(tx)

	var state schemaState
	if err := tx.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&state.version); err != nil {
		return schemaState{}, fmt.Errorf("read cache schema version: %w", err)
	}
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table'`).Scan(&state.tables); err != nil {
		return schemaState{}, fmt.Errorf("inspect cache database: %w", err)
	}
	var sourceState int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'source_state'`).Scan(&sourceState); err != nil {
		return schemaState{}, fmt.Errorf("inspect cache database: %w", err)
	}
	state.isCache = sourceState > 0
	return state, nil
}

// createSchema applies schemaSQL and stamps schemaVersion in one transaction.
// The DDL is fully idempotent, so concurrent creators serialized by
// _txlock=immediate each apply it harmlessly.
func createSchema(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin cache schema creation: %w", err)
	}
	defer rollback(tx)

	if _, err := tx.ExecContext(ctx, schemaSQL); err != nil {
		return fmt.Errorf("create cache schema: %w", err)
	}
	// PRAGMA cannot take bind parameters; the version is an internal constant.
	if _, err := tx.ExecContext(ctx, fmt.Sprintf(`PRAGMA user_version = %d`, schemaVersion)); err != nil {
		return fmt.Errorf("record cache schema version %d: %w", schemaVersion, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit cache schema creation: %w", err)
	}
	return nil
}

// resetOutdatedDataVersions invalidates the consolidation state of every source
// cached under an older dataVersion: clearing the fingerprint makes NeedsSync
// fire, zeroing last_safe_cutoff_ms makes the next sync collect from the
// beginning of time — fillSource's boundary delete then replaces every stale
// row (including rows whose message ids no longer exist upstream) — and
// zeroing last_synced_ms makes the read path's staleness check spawn that sync
// on the first request instead of waiting out the staleness window. A bump of
// dataVersion alone would only trigger an incremental sync that leaves
// previously consolidated rows untouched.
//
// Until the re-collection completes, reads stay correct: a zero cutoff means
// the cache serves nothing and the live source covers the whole window.
func (s *Store) resetOutdatedDataVersions(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE source_state
		SET fingerprint = '', last_safe_cutoff_ms = 0, fresh_through_ms = 0, last_synced_ms = 0, data_version = ?
		WHERE data_version != ?
	`, dataVersion, dataVersion)
	if err != nil {
		return fmt.Errorf("reset outdated cache data versions: %w", err)
	}
	return nil
}
