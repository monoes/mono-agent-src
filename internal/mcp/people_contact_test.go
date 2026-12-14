package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/peoplepatch"
)

// person_upsert takes the contact fields and match_on, person_get returns
// them, and an agent cannot lift a do-not-contact mark.
func TestPersonUpsertContactFields(t *testing.T) {
	s := newTestServerAllowMutations(t, true)
	ctx := context.Background()
	call := func(name, args string) (string, error) {
		return callToolDefault(ctx, s, name, json.RawMessage(args))
	}
	out, err := call("person_upsert", `{"emails":["Info@Acme.example"],"phones":"+49 30 1234","company":"Acme","external_id":"dir-1",
		"custom_fields":{"tier":"gold"},"suppressed":true}`)
	if err != nil {
		t.Fatal(err)
	}
	var r struct {
		PersonID string `json:"person_id"`
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil || r.PersonID == "" {
		t.Fatalf("%s %v", out, err)
	}
	out, err = call("person_upsert", `{"match_on":"external_id","external_id":"dir-1","city":"Berlin"}`)
	if err != nil || !strings.Contains(out, r.PersonID) {
		t.Fatalf("match_on: %s %v", out, err)
	}
	if _, err := call("person_upsert", `{"match_on":"email","emails":"info@acme.example","suppressed":false}`); !errors.Is(err, peoplepatch.ErrNotOperator) &&
		(err == nil || !strings.Contains(err.Error(), peoplepatch.ErrNotOperator.Error())) {
		t.Fatalf("unsuppress through MCP: %v", err)
	}
	// Deleting the suppressed person and saving them again would lift the mark.
	if _, err := call("person_delete", `{"person_id":"`+r.PersonID+`"}`); !errors.Is(err, peoplepatch.ErrNotOperator) &&
		(err == nil || !strings.Contains(err.Error(), peoplepatch.ErrNotOperator.Error())) {
		t.Fatalf("person_delete of a suppressed person through MCP: %v", err)
	}
	// Reading a person marks the session untrusted, so the refusals are tried first.
	out, err = call("person_get", `{"person_id":"`+r.PersonID+`"}`)
	if err != nil {
		t.Fatal(err)
	}
	got := out
	var text string
	if json.Unmarshal([]byte(out), &text) == nil {
		got = text
	}
	for _, want := range []string{`"platform":"GENERIC"`, `"emails":["info@acme.example"]`, `"company":"Acme"`, `"city":"Berlin"`,
		`"custom_fields":{"tier":"gold"}`, `"suppressed":true`} {
		if !strings.Contains(got, want) {
			t.Errorf("person_get lacks %s: %s", want, got)
		}
	}
}
