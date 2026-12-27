package tasks

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/storage"
)

func TestPersonalBoardQueriesUsePartialIndex(t *testing.T) {
	db, err := storage.NewDatabase(filepath.Join(t.TempDir(), "board-index.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.ApplyMigrations(); err != nil {
		t.Fatal(err)
	}

	queries := []struct {
		name string
		sql  string
		args []any
	}{
		{"countsSQL", countsSQL, []any{"default"}},
		{"openTasksSQL", openTasksSQL, []any{"default"}},
		{
			"BoardColumn",
			`SELECT ` + taskCols + ` FROM tasks WHERE profile_id = ? AND session_id IS NULL AND status = ? ORDER BY position, id`,
			[]any{"default", string(StatusReady)},
		},
	}

	for _, tc := range queries {
		t.Run(tc.name, func(t *testing.T) {
			rows, err := db.DB.Query(`EXPLAIN QUERY PLAN `+tc.sql, tc.args...)
			if err != nil {
				t.Fatalf("EXPLAIN QUERY PLAN: %v", err)
			}
			defer rows.Close()
			var plan []string
			for rows.Next() {
				var id, parent, notused int
				var detail string
				if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
					t.Fatal(err)
				}
				plan = append(plan, detail)
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			joined := strings.Join(plan, "\n")
			if !strings.Contains(joined, "idx_tasks_personal_board") {
				t.Errorf("query plan did not use idx_tasks_personal_board:\n%s", joined)
			}
		})
	}
}
