package cache

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"opencode-dashboard/internal/stats"
)

// Keep the complete value, including its pricing revision and note. Null
// provenance has no dictionary entry. Repeated rows pay only a map lookup.
type provenanceIDs map[stats.CostProvenance]int64

func (ids provenanceIDs) id(ctx context.Context, tx *sql.Tx, p *stats.CostProvenance) (any, error) {
	if p == nil {
		return nil, nil
	}
	if id, ok := ids[*p]; ok {
		return id, nil
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	value := string(raw)
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO cost_provenance(value) VALUES (?)`, value); err != nil {
		return nil, err
	}
	var id int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM cost_provenance WHERE value = ?`, value).Scan(&id); err != nil {
		return nil, err
	}
	ids[*p] = id
	return id, nil
}

// Staged batches carry values, never dictionary ids. Sweep on replacement,
// not on each incremental update (which would scan all messages).
func pruneProvenance(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM cost_provenance WHERE id NOT IN
 (SELECT DISTINCT provenance_id FROM message_index WHERE provenance_id IS NOT NULL)`)
	return err
}

// A single partition serves session, project and processing-mode queries.
// Preserve session ids until the final GROUP BY for cross-hour distinctness.
func insertActivityHourly(ctx context.Context, tx *sql.Tx, where string, args []any) error {
	if _, err := tx.ExecContext(ctx, `
 INSERT INTO hourly_activity
 SELECT source_id, (time_created_ms / 3600000) * 3600000,
        session_id, project_id, role, processing_mode, cost_status, COUNT(*),
        SUM(cost), SUM(input_tokens), SUM(output_tokens), SUM(reasoning_tokens),
        SUM(cache_read_tokens), SUM(cache_write_tokens)
 FROM message_index WHERE `+where+` GROUP BY 1,2,3,4,5,6,7`, args...); err != nil {
		return fmt.Errorf("refresh hourly activity: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
 INSERT INTO hourly_tools
 SELECT source_id, (time_created_ms / 3600000) * 3600000, session_id, tool_name, status, COUNT(*)
 FROM tool_index WHERE `+where+` GROUP BY 1,2,3,4,5`, args...); err != nil {
		return fmt.Errorf("refresh hourly tools: %w", err)
	}
	return nil
}

type activityKind int

const (
	messageActivity activityKind = iota
	toolActivity
)

// relation returns a weighted row set. Only complete UTC hours use the
// materialized tables. Narrow windows and both partial edges stay exact.
func (kind activityKind) relation(sourceID string, startMs, endMs int64) (string, []any) {
	hourly, detail := "hourly_activity", "message_index"
	fields := "session_id, project_id, role, processing_mode, cost_status, cost, input_tokens, output_tokens, reasoning_tokens, cache_read_tokens, cache_write_tokens"
	if kind == toolActivity {
		hourly, detail, fields = "hourly_tools", "tool_index", "session_id, tool_name, status"
	}
	parts := splitOverviewMillis(startMs, endMs)
	var selects []string
	var args []any
	add := func(table, col, n string, start, end int64) {
		selects = append(selects, `SELECT source_id, `+col+` AS time_created_ms, `+fields+`, `+n+` AS n FROM `+table+
			` WHERE source_id = ? AND `+col+` >= ? AND `+col+` < ?`)
		args = append(args, sourceID, start, end)
	}
	if parts.hasFullHours() {
		add(hourly, "bucket_start_ms", "n", parts.fullStart, parts.fullEnd)
	}
	for _, edge := range parts.edges {
		add(detail, "time_created_ms", "1", edge.start, edge.end)
	}
	if len(selects) == 0 {
		add(detail, "time_created_ms", "1", startMs, endMs)
	}
	return "(" + strings.Join(selects, " UNION ALL ") + ")", args
}
