package mcp

import (
	"encoding/json"
	"strings"
	"testing"
)

// node_list search narrows to the types whose name holds every word.
func TestNodeListSearch(t *testing.T) {
	s := newTestServer(t)
	list := func(args map[string]interface{}) (types []string) {
		t.Helper()
		var out []struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal([]byte(callInto(t, s, "node_list", args, nil)), &out); err != nil {
			t.Fatal(err)
		}
		for _, n := range out {
			types = append(types, n.Type)
		}
		return types
	}
	for _, search := range []string{"google sheets", "Sheets GOOGLE", "google_sheets"} {
		got := list(map[string]interface{}{"search": search})
		if len(got) == 0 || len(got) > 5 {
			t.Fatalf("search %q = %v", search, got)
		}
		for _, n := range got {
			if !strings.Contains(n, "google_sheets") {
				t.Fatalf("search %q returns %s", search, n)
			}
		}
	}
	if got := list(map[string]interface{}{"search": "no such node at all"}); len(got) != 0 {
		t.Fatalf("a search that matches nothing = %v", got)
	}
	if got := list(map[string]interface{}{"search": "schedule", "category": "trigger"}); len(got) != 1 || got[0] != "trigger.schedule" {
		t.Fatalf("search within a category = %v", got)
	}
}
