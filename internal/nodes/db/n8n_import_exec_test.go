package dbnodes_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/monoes/mono-agent/internal/n8nimport"
	dbnodes "github.com/monoes/mono-agent/internal/nodes/db"
	"github.com/monoes/mono-agent/internal/workflow"
)

func convertNodeForExec(t *testing.T, n8nNode map[string]interface{}) map[string]interface{} {
	t.Helper()
	credKey := "postgres"
	if n8nNode["type"] == "n8n-nodes-base.mySql" {
		credKey = "mySql"
	}
	n8nNode["credentials"] = map[string]interface{}{
		credKey: map[string]interface{}{"id": "1", "name": "DB"},
	}
	wfJSON, err := json.Marshal(map[string]interface{}{
		"name": "e2e",
		"nodes": []interface{}{
			map[string]interface{}{
				"name":        "Trigger",
				"type":        "n8n-nodes-base.manualTrigger",
				"typeVersion": 1,
				"position":    []int{0, 0},
				"parameters":  map[string]interface{}{},
			},
			n8nNode,
		},
		"connections": map[string]interface{}{
			"Trigger": map[string]interface{}{
				"main": [][]map[string]interface{}{
					{{"node": n8nNode["name"], "type": "main", "index": 0}},
				},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	file, rep, err := n8nimport.Convert(wfJSON)
	if err != nil {
		t.Fatalf("Convert: %v", err)
	}
	if !rep.Complete {
		t.Fatalf("import not complete:\n%s", rep.Text())
	}
	b, err := json.Marshal(file)
	if err != nil {
		t.Fatal(err)
	}
	wf, err := workflow.ParseWorkflowFileBytes(b)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return wf.Nodes[1].Config
}

// Regression test for mcp-import-1: imported Postgres and MySQL executeQuery
// SELECT nodes must return the actual rows, not {rows_affected}.
func TestImportedExecuteQueryReturnsRows(t *testing.T) {
	t.Run("postgres", func(t *testing.T) {
		cfg := convertNodeForExec(t, map[string]interface{}{
			"name":        "PG Select",
			"type":        "n8n-nodes-base.postgres",
			"typeVersion": 2.4,
			"position":    []int{0, 0},
			"parameters": map[string]interface{}{
				"operation": "executeQuery",
				"query":     "SELECT id, email FROM users WHERE org_id = $1",
				"options":   map[string]interface{}{"queryReplacement": "={{ $json.org_id }}"},
			},
		})
		cfg["connection_string"] = "postgres://user:pass@localhost:5432/db"

		mock := dbnodes.WithMockSQLForTest(t)
		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT id, email FROM users WHERE org_id = $1`).
			WithArgs("42").
			WillReturnRows(sqlmock.NewRows([]string{"id", "email"}).
				AddRow(1, "ada@example.com").
				AddRow(2, "bob@example.com"))
		mock.ExpectCommit()

		out, err := (&dbnodes.PostgresNode{}).Execute(context.Background(), workflow.NodeInput{
			Items: []workflow.Item{workflow.NewItem(map[string]interface{}{"org_id": "42"})},
		}, cfg)
		if err != nil {
			t.Fatalf("Execute: %v", err)
		}
		if len(out) != 1 || len(out[0].Items) != 2 {
			t.Fatalf("expected 2 rows, got %+v", out)
		}
		if out[0].Items[0].JSON["email"] != "ada@example.com" || out[0].Items[1].JSON["email"] != "bob@example.com" {
			t.Fatalf("unexpected row contents: %+v", out[0].Items)
		}
	})

	t.Run("mysql", func(t *testing.T) {
		cfg := convertNodeForExec(t, map[string]interface{}{
			"name":        "MySQL Select",
			"type":        "n8n-nodes-base.mySql",
			"typeVersion": 2.4,
			"position":    []int{0, 0},
			"parameters": map[string]interface{}{
				"operation": "executeQuery",
				"query":     "SELECT id, email FROM users WHERE org_id = $1",
				"options":   map[string]interface{}{"queryReplacement": "={{ $json.org_id }}"},
			},
		})
		cfg["connection_string"] = "user:pass@tcp(localhost:3306)/db"

		mock := dbnodes.WithMockSQLForTest(t)
		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT id, email FROM users WHERE org_id = ?`).
			WithArgs("42").
			WillReturnRows(sqlmock.NewRows([]string{"id", "email"}).
				AddRow(10, "carol@example.com"))
		mock.ExpectCommit()

		out, err := (&dbnodes.MySQLNode{}).Execute(context.Background(), workflow.NodeInput{
			Items: []workflow.Item{workflow.NewItem(map[string]interface{}{"org_id": "42"})},
		}, cfg)
		if err != nil {
			t.Fatalf("Execute: %v", err)
		}
		if len(out) != 1 || len(out[0].Items) != 1 || out[0].Items[0].JSON["email"] != "carol@example.com" {
			t.Fatalf("unexpected mysql rows: %+v", out)
		}
	})
}

// Regression test for mcp-import-4: imported select/update filters bind item
// values as query arguments instead of pasting them into WHERE text, preventing
// SQL injection and apostrophe syntax errors.
func TestImportedSelectAndUpdateBindFilterArgs(t *testing.T) {
	t.Run("postgres_update_injection_and_apostrophe", func(t *testing.T) {
		cfg := convertNodeForExec(t, map[string]interface{}{
			"name":        "Update User",
			"type":        "n8n-nodes-base.postgres",
			"typeVersion": 2.5,
			"position":    []int{0, 0},
			"parameters": map[string]interface{}{
				"operation": "update",
				"schema":    map[string]interface{}{"__rl": true, "value": "crm", "mode": "list"},
				"table":     map[string]interface{}{"__rl": true, "value": "users", "mode": "list"},
				"columns": map[string]interface{}{
					"mappingMode":     "defineBelow",
					"value":           map[string]interface{}{"email": "={{ $json.email }}", "name": "={{ $json.name }}"},
					"matchingColumns": []interface{}{"email"},
				},
			},
		})
		cfg["connection_string"] = "postgres://user:pass@localhost:5432/db"

		mock := dbnodes.WithMockSQLForTest(t)
		mock.ExpectBegin()
		mock.ExpectQuery(`UPDATE "crm"."users" SET "name" = $1 WHERE "email" = $2 RETURNING *`).
			WithArgs("Attacker", "x' OR '1'='1").
			WillReturnRows(sqlmock.NewRows([]string{"email", "name"}))
		mock.ExpectQuery(`UPDATE "crm"."users" SET "name" = $1 WHERE "email" = $2 RETURNING *`).
			WithArgs("O'Brien", "o'brien@x.com").
			WillReturnRows(sqlmock.NewRows([]string{"email", "name"}).AddRow("o'brien@x.com", "O'Brien"))
		mock.ExpectCommit()

		_, err := (&dbnodes.PostgresNode{}).Execute(context.Background(), workflow.NodeInput{
			Items: []workflow.Item{
				workflow.NewItem(map[string]interface{}{"email": "x' OR '1'='1", "name": "Attacker"}),
				workflow.NewItem(map[string]interface{}{"email": "o'brien@x.com", "name": "O'Brien"}),
			},
		}, cfg)
		if err != nil {
			t.Fatalf("Execute: %v", err)
		}
	})

	t.Run("mysql_select_apostrophe", func(t *testing.T) {
		cfg := convertNodeForExec(t, map[string]interface{}{
			"name":        "Find Customer",
			"type":        "n8n-nodes-base.mySql",
			"typeVersion": 2.4,
			"position":    []int{0, 0},
			"parameters": map[string]interface{}{
				"operation": "select",
				"table":     map[string]interface{}{"__rl": true, "value": "customers", "mode": "list"},
				"returnAll": true,
				"where": map[string]interface{}{
					"values": []interface{}{
						map[string]interface{}{"column": "email", "condition": "equal", "value": "={{ $json.email }}"},
					},
				},
			},
		})
		cfg["connection_string"] = "user:pass@tcp(localhost:3306)/db"

		mock := dbnodes.WithMockSQLForTest(t)
		mock.ExpectBegin()
		mock.ExpectQuery("SELECT * FROM `customers` WHERE `email` = ?").
			WithArgs("o'brien@x.com").
			WillReturnRows(sqlmock.NewRows([]string{"id", "email"}).AddRow(7, "o'brien@x.com"))
		mock.ExpectCommit()

		out, err := (&dbnodes.MySQLNode{}).Execute(context.Background(), workflow.NodeInput{
			Items: []workflow.Item{workflow.NewItem(map[string]interface{}{"email": "o'brien@x.com"})},
		}, cfg)
		if err != nil {
			t.Fatalf("Execute: %v", err)
		}
		if len(out) != 1 || len(out[0].Items) != 1 || out[0].Items[0].JSON["email"] != "o'brien@x.com" {
			t.Fatalf("unexpected output: %+v", out)
		}
	})
}
