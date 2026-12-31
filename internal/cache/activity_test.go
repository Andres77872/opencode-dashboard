package cache

import (
	"context"
	"testing"
)

// Compare the weighted populations before pagination. The same populations
// feed project, processing-mode, tool and per-session cost queries.
func assertActivityParity(t *testing.T, store *Store, id string, start, end int64) {
	t.Helper()
	ctx := context.Background()
	for _, kind := range []activityKind{messageActivity, toolActivity} {
		relation, args := kind.relation(id, start, end)
		table, keys := "message_index", "session_id,project_id,role,processing_mode,cost_status"
		totals := `, SUM(input_tokens), SUM(output_tokens), SUM(reasoning_tokens), SUM(cache_read_tokens), SUM(cache_write_tokens)`
		if kind == toolActivity {
			table, keys, totals = "tool_index", "session_id,tool_name,status", ""
		}
		expected := `SELECT ` + keys + `, COUNT(*)` + totals + ` FROM ` + table + ` WHERE source_id=? AND time_created_ms>=? AND time_created_ms<? GROUP BY ` + keys
		got := `SELECT ` + keys + `, SUM(n)` + totals + ` FROM ` + relation + ` GROUP BY ` + keys
		query := `WITH original AS (` + expected + `), weighted AS (` + got + `)
 SELECT EXISTS (SELECT * FROM original EXCEPT SELECT * FROM weighted)
 OR EXISTS (SELECT * FROM weighted EXCEPT SELECT * FROM original)`
		var different bool
		if err := store.db.QueryRowContext(ctx, query, append([]any{id, start, end}, args...)...).Scan(&different); err != nil {
			t.Fatal(err)
		}
		if different {
			t.Errorf("%s activity differs from the original rows", table)
		}
	}
}
