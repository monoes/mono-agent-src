package n8nimport_test

import (
	"encoding/json"
	"testing"

	"github.com/monoes/mono-agent/internal/n8nimport"
	"github.com/monoes/mono-agent/internal/workflow"
)

func convertSingleNode(t *testing.T, node map[string]interface{}) (workflow.WorkflowNode, *n8nimport.Report) {
	t.Helper()
	if _, hasCreds := node["credentials"]; !hasCreds {
		credKey := "postgres"
		if node["type"] == "n8n-nodes-base.mySql" {
			credKey = "mySql"
		}
		node["credentials"] = map[string]interface{}{
			credKey: map[string]interface{}{"id": "1", "name": "DB"},
		}
	}
	wfJSON, err := json.Marshal(map[string]interface{}{
		"name": "test",
		"nodes": []interface{}{
			map[string]interface{}{
				"name":        "Trigger",
				"type":        "n8n-nodes-base.manualTrigger",
				"typeVersion": 1,
				"position":    []int{0, 0},
				"parameters":  map[string]interface{}{},
			},
			node,
		},
		"connections": map[string]interface{}{
			"Trigger": map[string]interface{}{
				"main": [][]map[string]interface{}{
					{{"node": node["name"], "type": "main", "index": 0}},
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
	b, err := json.Marshal(file)
	if err != nil {
		t.Fatal(err)
	}
	wf, err := workflow.ParseWorkflowFileBytes(b)
	if err != nil {
		t.Fatalf("parse converted workflow: %v", err)
	}
	if len(wf.Nodes) != 2 {
		t.Fatalf("expected 2 nodes, got %d", len(wf.Nodes))
	}
	return wf.Nodes[1], rep
}

func TestPostgresAndMySQLExecuteQueryUsesN8nCompat(t *testing.T) {
	for _, tc := range []struct {
		name     string
		n8nType  string
		wantType string
		credKey  string
		wantCred string
	}{
		{"postgres", "n8n-nodes-base.postgres", "db.postgres", "postgres", "postgresql"},
		{"mysql", "n8n-nodes-base.mySql", "db.mysql", "mySql", "mysql"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n, rep := convertSingleNode(t, map[string]interface{}{
				"name":        "Query",
				"type":        tc.n8nType,
				"typeVersion": 2.4,
				"position":    []int{0, 0},
				"parameters": map[string]interface{}{
					"operation": "executeQuery",
					"query":     "SELECT id, email FROM users WHERE org_id = $1",
					"options":   map[string]interface{}{"queryReplacement": "={{ $json.org_id }}"},
				},
				"credentials": map[string]interface{}{
					tc.credKey: map[string]interface{}{"id": "1", "name": "DB"},
				},
			})
			if !rep.Complete || rep.Counts.ValidationErrors != 0 {
				t.Fatalf("expected complete import without validation errors, got:\n%s", rep.Text())
			}
			if n.Type != tc.wantType {
				t.Fatalf("type = %q, want %q", n.Type, tc.wantType)
			}
			if n.Config["operation"] != "executeQuery" {
				t.Errorf("operation = %v, want executeQuery", n.Config["operation"])
			}
			if n.Config["n8n_compat"] != true {
				t.Errorf("n8n_compat = %v, want true", n.Config["n8n_compat"])
			}
			if n.Config["credential_id"] != tc.wantCred {
				t.Errorf("credential_id = %v, want %q", n.Config["credential_id"], tc.wantCred)
			}
			if n.Config["query_replacement"] != "{{ $json.org_id }}" {
				t.Errorf("query_replacement = %v, want {{ $json.org_id }}", n.Config["query_replacement"])
			}
		})
	}
}

func TestPostgresAndMySQLV2FiltersUseParameterizedConditions(t *testing.T) {
	// Select filter must map to structured conditions (bound as query args),
	// never a raw SQL WHERE string with interpolated templates.
	n, rep := convertSingleNode(t, map[string]interface{}{
		"name":        "Find User",
		"type":        "n8n-nodes-base.postgres",
		"typeVersion": 2.5,
		"position":    []int{0, 0},
		"parameters": map[string]interface{}{
			"operation": "select",
			"schema":    map[string]interface{}{"__rl": true, "value": "crm", "mode": "list"},
			"table":     map[string]interface{}{"__rl": true, "value": "users", "mode": "list"},
			"where": map[string]interface{}{
				"values": []interface{}{
					map[string]interface{}{"column": "email", "condition": "equal", "value": "={{ $json.email }}"},
				},
			},
		},
	})
	if !rep.Complete {
		t.Fatalf("expected complete import, got:\n%s", rep.Text())
	}
	if _, hasWhere := n.Config["where"]; hasWhere {
		t.Fatalf("unexpected raw SQL 'where' key in config: %v", n.Config["where"])
	}
	if n.Config["schema"] != "crm" || n.Config["table"] != "users" {
		t.Errorf("schema/table = %v/%v, want crm/users", n.Config["schema"], n.Config["table"])
	}
	if n.Config["conditions"] == nil {
		t.Fatalf("expected structured 'conditions' in config, got %v", n.Config)
	}

	// Update with columns.matchingColumns must map to match_columns (bound as query args).
	upd, rep := convertSingleNode(t, map[string]interface{}{
		"name":        "Update User",
		"type":        "n8n-nodes-base.postgres",
		"typeVersion": 2.5,
		"position":    []int{0, 0},
		"parameters": map[string]interface{}{
			"operation": "update",
			"table":     map[string]interface{}{"__rl": true, "value": "users", "mode": "list"},
			"columns": map[string]interface{}{
				"mappingMode":     "defineBelow",
				"value":           map[string]interface{}{"email": "={{ $json.email }}", "name": "={{ $json.name }}"},
				"matchingColumns": []interface{}{"email"},
			},
		},
	})
	if !rep.Complete {
		t.Fatalf("expected complete update import, got:\n%s", rep.Text())
	}
	if _, hasWhere := upd.Config["where"]; hasWhere {
		t.Fatalf("unexpected raw SQL 'where' key in update config: %v", upd.Config["where"])
	}
	if upd.Config["data_mode"] != "define" {
		t.Errorf("data_mode = %v, want define", upd.Config["data_mode"])
	}
	if upd.Config["match_columns"] == nil {
		t.Errorf("expected match_columns in update config, got %v", upd.Config)
	}
}

func TestPostgresV1CommaListColumnsAndUpdateKey(t *testing.T) {
	n, rep := convertSingleNode(t, map[string]interface{}{
		"name":        "PG v1 Update",
		"type":        "n8n-nodes-base.postgres",
		"typeVersion": 1,
		"position":    []int{0, 0},
		"parameters": map[string]interface{}{
			"operation": "update",
			"schema":    "crm",
			"table":     "users",
			"columns":   "name:text, email",
			"updateKey": "user_id",
		},
	})
	if !rep.Complete {
		t.Fatalf("expected complete v1 import, got:\n%s", rep.Text())
	}
	if n.Config["n8n_compat"] != true {
		t.Errorf("n8n_compat = %v, want true", n.Config["n8n_compat"])
	}
	if n.Config["schema"] != "crm" || n.Config["table"] != "users" {
		t.Errorf("schema/table = %v/%v, want crm/users", n.Config["schema"], n.Config["table"])
	}
	if n.Config["columns"] != "name,email" {
		t.Errorf("columns = %v, want name,email", n.Config["columns"])
	}
	if n.Config["match_columns"] != "user_id" {
		t.Errorf("match_columns = %v, want user_id", n.Config["match_columns"])
	}

	// v1 update with omitted updateKey defaults match_columns to "id".
	n2, _ := convertSingleNode(t, map[string]interface{}{
		"name":        "PG v1 Update Default Key",
		"type":        "n8n-nodes-base.mySql",
		"typeVersion": 1,
		"position":    []int{0, 0},
		"parameters": map[string]interface{}{
			"operation": "update",
			"table":     "users",
			"columns":   "name,email",
		},
	})
	if n2.Config["match_columns"] != "id" {
		t.Errorf("default v1 match_columns = %v, want id", n2.Config["match_columns"])
	}
}
