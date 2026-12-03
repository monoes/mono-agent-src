package node

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/connections"
	"github.com/monoes/mono-agent/internal/secrets"
	"github.com/monoes/mono-agent/internal/workflow"
)

// `node run` resolves a node's config as the engine does for a node of a
// workflow: a node tested alone gets what it would get there.

func hmacHex(secret, value string) string {
	h := hmac.New(sha256.New, []byte(secret))
	h.Write([]byte(value))
	return hex.EncodeToString(h.Sum(nil))
}

func TestNodeRunEvaluatesExpressionsAsAWorkflowStepDoes(t *testing.T) {
	d := testDeps(nodeVaultTestDB(t), "default", true)
	out, err := runNodeSubcmdStdin(t, d,
		`{"config":{"operation":"{{ $json.op }}","type":"SHA256","value":"{{ $json.word }}"},"input":[{"json":{"op":"hash","word":"hello"}}]}`,
		"data.crypto")
	if err != nil {
		t.Fatalf("node run: %v\n%s", err, out)
	}
	sum := sha256.Sum256([]byte("hello"))
	if !strings.Contains(out, hex.EncodeToString(sum[:])) {
		t.Fatalf("the expressions were not evaluated:\n%s", out)
	}
}

func TestNodeRunExecuteOncePerItemResolvesEachItem(t *testing.T) {
	d := testDeps(nodeVaultTestDB(t), "default", true)
	out, err := runNodeSubcmdStdin(t, d,
		`{"config":{"operation":"hmac","type":"SHA256","secret":"{{ $json.k }}","value":"v","execute_once_per_item":true},"input":[{"json":{"k":"one"}},{"json":{"k":"two"}}]}`,
		"data.crypto")
	if err != nil {
		t.Fatalf("node run: %v\n%s", err, out)
	}
	for _, key := range []string{"one", "two"} {
		if !strings.Contains(out, hmacHex(key, "v")) {
			t.Errorf("item %q did not get its own config:\n%s", key, out)
		}
	}
}

func TestNodeRunResolvesASecretInAnyTopLevelFieldForTheUserOnly(t *testing.T) {
	dbPath := nodeVaultTestDB(t)
	seedVaultSecret(t, dbPath, "vs", "vsecret-777")
	d := testDeps(dbPath, "default", true)
	payload := `{"config":{"operation":"hmac","type":"SHA256","secret":"@secret:vs","value":"v"}}`

	out, err := runNodeSubcmdStdin(t, d, payload, "data.crypto")
	if err != nil || !strings.Contains(out, hmacHex("vsecret-777", "v")) || strings.Contains(out, "vsecret-777") {
		t.Fatalf("the user's node run: %v\n%s", err, out)
	}

	// An agent's, without the profile's agent access: the step does not run.
	t.Setenv("CLAUDECODE", "1")
	out, err = runNodeSubcmdStdin(t, d, payload, "data.crypto")
	if err == nil || !strings.Contains(err.Error(), "@secret:vs is not read from the vault") ||
		strings.Contains(out, hmacHex("vsecret-777", "v")) || strings.Contains(out+err.Error(), "vsecret-777") {
		t.Fatalf("an agent's node run: %v\n%s", err, out)
	}
}

// A reference an expression produced from the input is data: it resolves for nobody.
func TestNodeRunResolvesNoSecretReferenceThatCameFromTheInput(t *testing.T) {
	dbPath := nodeVaultTestDB(t)
	seedVaultSecret(t, dbPath, "vs", "vsecret-777")
	d := testDeps(dbPath, "default", true)
	out, err := runNodeSubcmdStdin(t, d,
		`{"config":{"operation":"hmac","type":"SHA256","secret":"{{ $json.k }}","value":"v"},"input":[{"json":{"k":"@secret:vs"}}]}`,
		"data.crypto")
	if err == nil || !strings.Contains(err.Error(), "came from the run's data or an expression") ||
		strings.Contains(out, hmacHex("vsecret-777", "v")) {
		t.Fatalf("a reference from the input: %v\n%s", err, out)
	}
}

// The saved connection's secret still goes nowhere else when an expression builds the host, even for the user.
func TestNodeRunRefusesAConnectionHostBuiltByAnExpression(t *testing.T) {
	srv, got := requestRecorder(t)
	d := emailDeps(t, newFakeSMTP(t, "127.0.0.1:0"))
	out, err := runNodeSubcmdStdin(t, d, `{"config":{"operation":"send_message","token":"x","base_url":"{{ $json.u }}","credential_id":"`+mailConn+`","to":"a@example.test","subject":"s","body":"b","smtp_host":"{{ $json.h }}"},"input":[{"json":{"h":"127.0.0.1","u":"`+srv.URL+`"}}]}`,
		"comm.email_send")
	if !errors.Is(err, workflow.ErrCredentialDestination) {
		t.Fatalf("err = %v\n%s", err, out)
	}
	if b := got(); len(b) != 0 {
		t.Fatalf("the listener got %q", b)
	}
}

// A send that reads a granted secret is refused as in a run: nothing is sent, and no card keeps the value.
func TestNodeRunAgentSendWithAGrantedSecretIsRefusedAsInARun(t *testing.T) {
	relay := newFakeSMTP(t, "127.0.0.1:0")
	d := emailDeps(t, relay)
	db, err := d.OpenDB()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const value = "vsecret-send-9191"
	if _, err := secrets.Add(context.Background(), db.DB, "default", "secret", "sendsecret", map[string]string{"secret": value}, "", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := secrets.SetAgentAccessGrant(context.Background(), db.DB, "default", secrets.AccessGrant{AnyHost: true}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = secrets.SetAgentAccess(context.Background(), db.DB, "default", false) })
	t.Setenv("CLAUDECODE", "1")
	out, err := runNodeSubcmdStdin(t, d, emailPayload(t, map[string]interface{}{"credential_id": mailConn,
		"from": "me@mail.test", "to": "a@example.test", "subject": "s", "body": "@secret:sendsecret"}), "comm.email_send")
	if !errors.Is(err, secrets.ErrPublishesSecret) || strings.Contains(out+err.Error(), value) {
		t.Fatalf("err = %v\n%s", err, out)
	}
	if _, mails := relay.got(); mails != 0 {
		t.Fatalf("%d mails went out", mails)
	}
	var cards int
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM hil_pending`).Scan(&cards); err != nil || cards != 0 {
		t.Fatalf("%d cards queued (%v)", cards, err)
	}
}

// An agent's `node run` does not hand one service's connection to another's node.
func TestNodeRunAgentRefusesAnotherPlatformsConnection(t *testing.T) {
	dbPath := nodeVaultTestDB(t)
	d := testDeps(dbPath, "default", false)
	db, err := d.OpenDB()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	data := map[string]interface{}{"access_token": "ghp-secret-value"}
	conn := &connections.Connection{Platform: "github", Method: connections.MethodAPIKey, ProfileID: "default", Data: data}
	if err := connections.NewStore(db.DB).Save(context.Background(), conn); err != nil {
		t.Fatal(err)
	}
	d.ResolveCredential = func(context.Context, *connections.Store, string, string) (map[string]interface{}, error) {
		return data, nil
	}
	t.Setenv("CLAUDECODE", "1")
	for _, named := range []string{conn.ID, "github"} {
		out, err := runNodeSubcmdStdin(t, d, `{"config":{"operation":"list_channels"}}`, "comm.slack", "--credential", named)
		if !errors.Is(err, connections.ErrPlatformMismatch) || strings.Contains(out+err.Error(), "ghp-secret-value") {
			t.Errorf("--credential %s: %v\n%s", named, err, out)
		}
	}
}
