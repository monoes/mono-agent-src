package mcp

import (
	"encoding/json"
	"strings"
	"testing"
)

// An agent reads back what became of its sends, in every state and without a
// way to decide one: hil_get and hil_sends are read tools, scoped to the
// profile, with credential-named keys redacted and long texts cut.
func TestHilSendReadTools(t *testing.T) {
	s := newTestServer(t) // read-only
	var out interface{}
	callInto(t, s, "hil_sends", map[string]interface{}{}, &out) // builds the runtime
	db := s.rt.db.DB
	add := func(id, status, profile, ro, ed, nc string) {
		t.Helper()
		exec := "send:" + id
		if nc == "{}" {
			exec = "exec-" + id
		}
		if _, err := db.Exec(`INSERT INTO hil_pending (id, execution_id, workflow_id, node_id, node_name, status, readonly_data, editable_data, node_config, profile_id, created_at)
			VALUES (?, ?, '', 'n', 'send:dm', ?, ?, ?, ?, ?, ?)`, id, exec, status, ro, ed, nc, profile, "2026-11-0"+id[len(id)-1:]+" 10:00:00"); err != nil {
			t.Fatal(err)
		}
	}
	card := `{"kind":"send","id":"x","action":"dm","channel":"instagram","recipient":{"name":"Ada"},"preparedBy":{"agentId":"coder-lead"}}`
	text, _ := json.Marshal(map[string]string{"text": "hello " + strings.Repeat("y", 900)})
	add("send-1", "pending", "default", card, string(text), `{"kind":"send"}`)
	add("send-2", "failed", "default", strings.Replace(card, "coder-lead", "other", 1), `{"text":"two"}`,
		`{"kind":"send","error":"smtp said no","result":{"api_token":"tok-should-not-show"}}`)
	add("send-3", "pending", "elsewhere", card, `{"text":"another profile"}`, `{"kind":"send"}`)
	add("item-4", "rejected", "default", `{"password":"pw-should-not-show","title":"review"}`, `{}`, `{}`)

	sends := func(args map[string]interface{}) (ids []string, raw string) {
		t.Helper()
		var res struct {
			Items []struct {
				ID string `json:"id"`
			} `json:"items"`
		}
		raw = callInto(t, s, "hil_sends", args, &res)
		for _, it := range res.Items {
			ids = append(ids, it.ID)
		}
		return ids, raw
	}
	ids, raw := sends(map[string]interface{}{})
	if strings.Join(ids, " ") != "send-2 send-1" || strings.Contains(raw, strings.Repeat("y", 600)) || strings.Contains(raw, "tok-should-not-show") {
		t.Fatalf("hil_sends = %v %s", ids, raw)
	}
	if ids, _ := sends(map[string]interface{}{"state": "pending", "prepared_by": "coder-lead"}); strings.Join(ids, " ") != "send-1" {
		t.Fatalf("filtered = %v", ids)
	}
	if ids, raw := sends(map[string]interface{}{"limit": 1}); len(ids) != 1 || !strings.Contains(raw, `"truncated": true`) {
		t.Fatalf("limited = %v %s", ids, raw)
	}
	wantErr(t, s, "hil_sends", map[string]interface{}{"state": "gone"}, "must be one of")

	got := callInto(t, s, "hil_get", map[string]interface{}{"id": "send-2"}, nil)
	if !strings.Contains(got, `"state": "failed"`) || !strings.Contains(got, "smtp said no") || strings.Contains(got, "tok-should-not-show") {
		t.Fatalf("hil_get of a failed send: %s", got)
	}
	got = callInto(t, s, "hil_get", map[string]interface{}{"id": "item-4"}, nil)
	if !strings.Contains(got, `"status": "rejected"`) || strings.Contains(got, "pw-should-not-show") {
		t.Fatalf("hil_get of a workflow item: %s", got)
	}
	wantErr(t, s, "hil_get", map[string]interface{}{"id": "send-3"}, "not found")

	list := callInto(t, s, "hil_list", map[string]interface{}{}, nil)
	if !strings.Contains(list, `"kind": "send"`) || !strings.Contains(list, "Ada") || strings.Contains(list, "another profile") {
		t.Fatalf("hil_list: %s", list)
	}
}
