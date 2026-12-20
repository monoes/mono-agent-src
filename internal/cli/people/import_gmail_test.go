package people

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/monoes/mono-agent/internal/connections"
	"github.com/monoes/mono-agent/internal/vault"
	"github.com/monoes/mono-agent/internal/workflow"
)

// gmailImportStub stands in for people.import_gmail_contacts (tested in
// internal/nodes/people): it records the config and profile it ran with.
type gmailImportStub struct {
	config  map[string]interface{}
	profile string
}

func (s *gmailImportStub) Type() string { return gmailImportNode }

func (s *gmailImportStub) Execute(ctx context.Context, _ workflow.NodeInput, config map[string]interface{}) ([]workflow.NodeOutput, error) {
	s.config = config
	s.profile, _ = vault.ProfileIDFromContext(ctx)
	return []workflow.NodeOutput{
		{Handle: "main", Items: []workflow.Item{
			workflow.NewItem(map[string]interface{}{"person_id": "p1", "email": "alice@x.com", "name": "Alice", "action": "created",
				"thread_count": 2, "last_message_at": "2026-11-01T09:00:00Z"}),
			workflow.NewItem(map[string]interface{}{"person_id": "", "email": "noreply@x.com", "action": "skipped",
				"reason": "automated sender", "thread_count": 1}),
		}},
		{Handle: "summary", Items: []workflow.Item{workflow.NewItem(map[string]interface{}{
			"messages_read": 3, "created": 1, "merged": 0, "skipped": 1})}},
	}, nil
}

func runImportGmail(t *testing.T, cfg *testConfig, stub *gmailImportStub, resolved *string, args ...string) (string, error) {
	t.Helper()
	d := testDeps(cfg)
	d.NodeRegistry = func(*sql.DB) *workflow.NodeTypeRegistry {
		r := workflow.NewNodeTypeRegistry()
		r.Register(gmailImportNode, func() workflow.NodeExecutor { return stub })
		return r
	}
	d.ResolveCredential = func(_ context.Context, _ *connections.Store, conn, _ string) (map[string]interface{}, error) {
		*resolved = conn
		return map[string]interface{}{"access_token": "tok"}, nil
	}
	var err error
	out := captureStdout(t, func() {
		var cmd *cobra.Command = NewCommand(d)
		cmd.SetArgs(append([]string{"import-gmail"}, args...))
		err = cmd.Execute()
	})
	return out, err
}

func TestPeopleImportGmailRunsTheNode(t *testing.T) {
	cfg, _ := newReviewCLITestDB(t)
	cfg.JSONOutput = true
	stub := &gmailImportStub{}
	var resolved string
	out, err := runImportGmail(t, cfg, stub, &resolved,
		"--connection", "work-gmail", "--query", "newer_than:1y", "--label", "INBOX", "--max", "50", "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	if resolved != "work-gmail" || stub.profile != "default" {
		t.Fatalf("resolved connection %q, profile %q", resolved, stub.profile)
	}
	c := stub.config
	if c["access_token"] != "tok" || c["query"] != "newer_than:1y" || c["label"] != "INBOX" || c["max_messages"] != 50 || c["dry_run"] != true {
		t.Fatalf("node config = %v", c)
	}
	var rep gmailImportReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("output is not the JSON report: %v\n%s", err, out)
	}
	if len(rep.Senders) != 2 || rep.Senders[0]["email"] != "alice@x.com" || rep.Summary["created"] != float64(1) {
		t.Fatalf("report = %+v", rep)
	}
}

func TestPeopleImportGmailPrintsAReport(t *testing.T) {
	cfg, _ := newReviewCLITestDB(t)
	cfg.JSONOutput = false
	var resolved string
	out, err := runImportGmail(t, cfg, &gmailImportStub{}, &resolved, "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	if resolved != "gmail" {
		t.Fatalf("default connection = %q, want gmail", resolved)
	}
	for _, want := range []string{"alice@x.com", "automated sender", "3 messages read, 1 created, 0 merged, 1 skipped (dry run: nothing was changed)"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestPeopleImportGmailRefusesAnotherServicesConnection(t *testing.T) {
	cfg, db := newReviewCLITestDB(t)
	if err := connections.NewStore(db.DB).Save(context.Background(), &connections.Connection{ID: "c-outlook", Platform: "outlook",
		Method: connections.MethodOAuth, Label: "work mail", Status: "active", ProfileID: "default",
		Data: map[string]interface{}{"access_token": "ms-token"}}); err != nil {
		t.Fatal(err)
	}
	stub := &gmailImportStub{}
	var resolved string
	_, err := runImportGmail(t, cfg, stub, &resolved, "--connection", "c-outlook")
	if err == nil || exitCode(err) != 4 || !strings.Contains(err.Error(), "not a gmail one") {
		t.Fatalf("err = %v, want an exit-4 platform refusal", err)
	}
	if resolved != "" || stub.config != nil {
		t.Fatal("the outlook connection was resolved or the import ran")
	}
}

// --connection gmail resolves the profile's gmail connection by its id, the
// one whose platform was checked.
func TestPeopleImportGmailResolvesTheCheckedConnection(t *testing.T) {
	cfg, db := newReviewCLITestDB(t)
	if err := connections.NewStore(db.DB).Save(context.Background(), &connections.Connection{ID: "c-gmail", Platform: "gmail",
		Method: connections.MethodOAuth, Label: "my gmail", Status: "active", ProfileID: "default",
		Data: map[string]interface{}{"access_token": "g-token"}}); err != nil {
		t.Fatal(err)
	}
	stub := &gmailImportStub{}
	var resolved string
	if _, err := runImportGmail(t, cfg, stub, &resolved, "--connection", "gmail"); err != nil {
		t.Fatal(err)
	}
	if resolved != "c-gmail" || stub.config["credential_id"] != "c-gmail" {
		t.Fatalf("resolved %q, credential_id %v; want c-gmail", resolved, stub.config["credential_id"])
	}
}

func TestPeopleImportGmailRejectsMaxBelowOne(t *testing.T) {
	cfg, _ := newReviewCLITestDB(t)
	var resolved string
	if _, err := runImportGmail(t, cfg, &gmailImportStub{}, &resolved, "--max", "0"); err == nil || exitCode(err) != 3 {
		t.Fatalf("err = %v, want exit 3", err)
	}
}
