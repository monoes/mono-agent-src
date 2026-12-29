package secrets

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/testdb"
)

func TestUnresolveTrackedDoesNotCorruptInsertedTokens(t *testing.T) {
	a := &accessState{seen: map[string]struct{}{}, forms: map[string]trackedForm{}, names: map[string]struct{}{}}
	a.track("api_key", "super-long-secret-value-12345")
	// Value that is a substring of the token syntax "[[held-secret:api_key:...]]"
	a.track("other", "secret")
	ctx := context.WithValue(context.Background(), accessKey{}, a)
	tok := func(n string) string { return "[[held-secret:" + n + ":0123456789abcdef0123456789abcdef]]" }

	out, ok := UnresolveTracked(ctx, "auth=super-long-secret-value-12345", tok)
	if !ok {
		t.Fatal("UnresolveTracked returned ok=false")
	}
	want := "auth=" + tok("api_key")
	if out != want {
		t.Fatalf("got %q, want %q (token was corrupted by later secret)", out, want)
	}
}

func TestResolveHeldAllOrNothingOnSecondTokenFailure(t *testing.T) {
	db := testdb.Open(t).DB
	ctx := context.Background()
	if _, err := Add(ctx, db, "default", "secret", "tok_one", map[string]string{"secret": "secret-one-value"}, "", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := SetAgentAccessGrant(ctx, db, "default", AccessGrant{
		Secrets: []string{"tok_one", "tok_two"},
		AnyHost: true,
		Level:   "use",
	}); err != nil {
		t.Fatal(err)
	}
	goodMAC := "0123456789abcdef0123456789abcdef"
	badMAC := "fedcba9876543210fedcba9876543210"
	in := HeldToken("tok_one", goodMAC) + " and " + HeldToken("tok_two", badMAC)
	var resolved []string
	_, err := ResolveHeld(ctx, db, "default", in, HeldOptions{
		Card:     "card-1",
		NodeType: "http.request",
		Verify:   func(name, mac string) bool { return name == "tok_one" && mac == goodMAC },
		Resolved: &resolved,
	})
	if !errors.Is(err, ErrHeldRefused) {
		t.Fatalf("expected ErrHeldRefused, got %v", err)
	}
	if len(resolved) != 0 {
		t.Fatalf("ResolveHeld leaked first secret on second token failure: %v", resolved)
	}
	audit, err := AgentAccessAudit(ctx, db, "default")
	if err != nil {
		t.Fatal(err)
	}
	if len(audit) != 0 {
		t.Fatalf("ResolveHeld wrote audit rows despite refusal: %+v", audit)
	}
}

func TestFailedUpdateDoesNotRevokeNamedGrant(t *testing.T) {
	db := testdb.Open(t).DB
	ctx := context.Background()
	if _, err := Add(ctx, db, "default", "secret", "keep_me", map[string]string{"secret": "val-1"}, "", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := SetAgentAccessGrant(ctx, db, "default", AccessGrant{
		Secrets: []string{"keep_me"},
		AnyHost: true,
		Level:   "use",
	}); err != nil {
		t.Fatal(err)
	}
	newName := "keep_me"
	err := Update(ctx, db, "default", "sec-nonexistent", &newName, nil, nil, nil, map[string]string{"secret": "x"})
	if err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("expected not found error, got %v", err)
	}
	g, err := GetAgentAccess(ctx, db, "default")
	if err != nil || g == nil || len(g.Secrets) != 1 || g.Secrets[0] != "keep_me" {
		t.Fatalf("failed Update prematurely revoked named grant: %+v, err=%v", g, err)
	}
}
