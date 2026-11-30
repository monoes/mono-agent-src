package workflow

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

// A cut item says what it holds and how it starts, and reading it page by
// page gives the whole item, masked as the cut one is.
func TestTruncatedItemKeepsAHeadAndPagesWhole(t *testing.T) {
	body := strings.Repeat("héllo wörld ", 2000)
	items := []Item{{JSON: map[string]interface{}{"api_key": "sk-live-secret", "body": body, "rows": []interface{}{"a", "b"}}}}

	if _, ok := ShownItems(items, nil)[0].JSON["head"]; ok {
		t.Fatal("an agent's view of a cut item holds its content")
	}
	stub := ShownItemsWithHead(items, nil)[0].JSON
	head, _ := stub["head"].(string)
	keys, _ := stub["keys"].([]string)
	if stub["truncated"] != true || len(head) == 0 || len(head) > truncatedHeadBytes || !utf8.ValidString(head) ||
		strings.Join(keys, ",") != "api_key,body,rows" || strings.Contains(head, "sk-live-secret") {
		t.Fatalf("stub = %v", stub)
	}
	if b, _ := json.Marshal(stub); len(b) > MaxOutputItemBytes {
		t.Errorf("the stub is %d bytes", len(b))
	}

	var whole strings.Builder
	for offset := 0; ; {
		page, err := PageItem(items, nil, 0, "", offset, 1001)
		if err != nil {
			t.Fatal(err)
		}
		if !utf8.ValidString(page.Text) || len(page.Text) > 1001 {
			t.Fatalf("page at %d: %d bytes", offset, len(page.Text))
		}
		whole.WriteString(page.Text)
		if page.NextOffset == 0 {
			if whole.Len() != page.TotalBytes {
				t.Fatalf("read %d of %d bytes", whole.Len(), page.TotalBytes)
			}
			break
		}
		offset = page.NextOffset
	}
	var got map[string]interface{}
	if err := json.Unmarshal([]byte(whole.String()), &got); err != nil || got["body"] != body || got["api_key"] != RedactedValue {
		t.Fatalf("read back: %v, api_key %v", err, got["api_key"])
	}

	for field, want := range map[string]string{"body": body[:runeStart(body, 100)], "rows.1": "b", "api_key": RedactedValue} {
		page, err := PageItem(items, nil, 0, field, 0, len(want))
		if err != nil || page.Text != want {
			t.Errorf("field %s = %q, %v", field, page.Text, err)
		}
	}
	for _, bad := range []string{"nope", "rows.2", "api_key.x"} {
		if _, err := PageItem(items, nil, 0, bad, 0, 10); err == nil {
			t.Errorf("field %s: no error", bad)
		}
	}
	if _, err := PageItem(items, nil, 1, "", 0, 10); err == nil {
		t.Error("item 1 of 1: no error")
	}
}

func TestNodeRunPicksTheLastRunByDefault(t *testing.T) {
	nodes := []WorkflowExecutionNode{{NodeID: "a", NodeName: "Fetch", Status: "SUCCESS"}, {NodeID: "a", NodeName: "Fetch", Status: "FAILED"}}
	n, runs, err := NodeRun(nodes, "Fetch", -1)
	if err != nil || runs != 2 || n.Status != "FAILED" {
		t.Fatalf("%+v, %d, %v", n, runs, err)
	}
	if n, _, err = NodeRun(nodes, "a", 0); err != nil || n.Status != "SUCCESS" {
		t.Fatalf("%+v, %v", n, err)
	}
	if _, _, err = NodeRun(nodes, "b", -1); err == nil || !strings.Contains(err.Error(), "Fetch") {
		t.Fatalf("unknown node: %v", err)
	}
}
