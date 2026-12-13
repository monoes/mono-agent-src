package people

import (
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/cli/clicore"
	"github.com/monoes/mono-agent/internal/peoplereview"
	"github.com/monoes/mono-agent/internal/storage"
	"github.com/monoes/mono-agent/internal/workflow"
)

func flags(t *testing.T, db *storage.Database, id string) (suppressed int, consent, at string) {
	t.Helper()
	var atv sql.NullString
	if err := db.DB.QueryRow(`SELECT suppressed, consent, consent_at FROM people WHERE id = ?`, id).Scan(&suppressed, &consent, &atv); err != nil {
		t.Fatal(err)
	}
	return suppressed, consent, atv.String
}

func operatorOnly(err error) bool {
	var ce *clicore.Error
	var fields interface{ JSONErrorFields() map[string]any }
	return errors.As(err, &ce) && ce.Code == 3 && errors.As(err, &fields) && fields.JSONErrorFields()["code"] == "operator_only"
}

func TestPeopleSuppressAndConsent(t *testing.T) {
	cfg, db := newReviewCLITestDB(t)
	if _, err := runPeople(t, cfg, "suppress", "p1", "p2"); err != nil {
		t.Fatal(err)
	}
	if s1, _, _ := flags(t, db, "p1"); s1 != 1 {
		t.Fatalf("p1 suppressed = %d", s1)
	}
	if s2, _, _ := flags(t, db, "p2"); s2 != 1 {
		t.Fatalf("p2 suppressed = %d", s2)
	}
	if _, err := runPeople(t, cfg, "unsuppress", "p2"); err != nil {
		t.Fatal(err)
	}
	if s2, _, _ := flags(t, db, "p2"); s2 != 0 {
		t.Fatalf("p2 still suppressed")
	}

	if _, err := runPeople(t, cfg, "consent", "p2", "--set", "withdrawn", "--at", "2026-11-30T09:00:00+01:00"); err != nil {
		t.Fatal(err)
	}
	if _, c, at := flags(t, db, "p2"); c != "withdrawn" || !strings.HasPrefix(at, "2026-11-30") {
		t.Fatalf("p2 consent = %q at %q", c, at)
	}
	if _, err := runPeople(t, cfg, "consent", "p2", "--set", "GRANTED"); err != nil {
		t.Fatal(err)
	}
	if _, c, at := flags(t, db, "p2"); c != "granted" || at == "" {
		t.Fatalf("p2 consent = %q at %q, want granted now", c, at)
	}

	for _, args := range [][]string{
		{"consent", "p2", "--set", "maybe"},
		{"consent", "p2"},
		{"consent", "p2", "--set", "withdrawn", "--at", "yesterday"},
	} {
		if _, err := runPeople(t, cfg, args...); exitCode(err) != 3 {
			t.Errorf("%v: exit %d (%v), want 3", args, exitCode(err), err)
		}
	}
	if _, err := runPeople(t, cfg, "suppress", "p2", "nobody"); exitCode(err) != 2 {
		t.Fatalf("an unknown id: %v, want exit 2", err)
	}
	if s2, _, _ := flags(t, db, "p2"); s2 != 0 {
		t.Fatal("a refused suppress changed p2")
	}
}

// An agent may make a person harder to contact, never easier: suppress and
// withdraw work, unsuppress and granting or resetting consent are the
// user's.
func TestAnAgentOnlyMakesAPersonHarderToContact(t *testing.T) {
	for _, marker := range notOperatorMarkers {
		t.Run(marker, func(t *testing.T) {
			cfg, db := newReviewCLITestDB(t)
			if _, err := db.DB.Exec(`UPDATE people SET suppressed = 1, consent = 'withdrawn' WHERE id = 'p2'`); err != nil {
				t.Fatal(err)
			}
			t.Setenv(marker, "1")
			if _, err := runPeople(t, cfg, "suppress", "p1"); err != nil {
				t.Fatalf("suppress: %v", err)
			}
			if _, err := runPeople(t, cfg, "consent", "p1", "--set", "withdrawn"); err != nil {
				t.Fatalf("withdraw: %v", err)
			}
			if s, c, _ := flags(t, db, "p1"); s != 1 || c != "withdrawn" {
				t.Fatalf("p1 = %d %q", s, c)
			}
			for _, args := range [][]string{
				{"unsuppress", "p2"},
				{"consent", "p2", "--set", "granted"},
				{"consent", "p2", "--set", "unknown"},
			} {
				if _, err := runPeople(t, cfg, args...); !operatorOnly(err) || !strings.Contains(err.Error(), marker) {
					t.Errorf("%v as %s: %v, want exit 3 operator_only", args, marker, err)
				}
			}
			if s, c, _ := flags(t, db, "p2"); s != 1 || c != "withdrawn" {
				t.Fatalf("an agent lifted p2's flags: %d %q", s, c)
			}
		})
	}
}

// compose, compose --reply-to, reply and send-draft refuse a suppressed or
// consent-withdrawn person before the node runs; unknown consent sends.
func TestPeopleMessagesRefuseASuppressedPerson(t *testing.T) {
	sends := [][]string{
		{"messages", "compose", "p1", "--connection", "outlook", "--subject", "Hi", "--body", "Hello"},
		{"messages", "compose", "p1", "--connection", "outlook", "--body", "Thanks", "--reply-to", "m-in"},
		{"messages", "reply", "m-in", "--connection", "outlook", "--body", "Thanks"},
		{"messages", "send-draft", "m-draft"},
	}
	for _, c := range []struct {
		flags, want string
	}{
		{"suppressed = 1", "alice@x.com is marked do-not-contact"},
		{"consent = 'withdrawn', consent_at = '2026-11-30T09:00:00Z'", "alice@x.com withdrew consent on 2026-11-30"},
		{"consent = 'unknown'", ""},
	} {
		for _, args := range sends {
			t.Run(c.flags+" "+strings.Join(args[:2], " "), func(t *testing.T) {
				asOperator(t)
				dbPath := newMessagesCLITestDB(t)
				seedPersonMessage(t, dbPath, "m-in", "EXT-IN", "inbound", "alice@x.com", "read", `{"connection_id":"outlook"}`)
				seedPersonMessage(t, dbPath, "m-draft", "EXT-DRAFT", "outbound", "", "draft", `{"connection_id":"outlook"}`)
				withJevDB(t, dbPath, func(db *storage.Database) {
					if _, err := db.DB.Exec(`UPDATE people SET ` + c.flags + ` WHERE id = 'p1'`); err != nil {
						t.Fatal(err)
					}
				})
				runs := 0
				stubOutlookNode(t, func(*sql.DB, map[string]interface{}) ([]workflow.NodeOutput, error) {
					runs++
					return nodeOutput(map[string]interface{}{"status": "sent", "message_id": "EXT-NEW"}), nil
				})
				_, err := runPeople(t, &testConfig{DBPath: dbPath, ProfileID: "default", JSONOutput: true}, args...)
				if c.want == "" {
					if err != nil || runs != 1 {
						t.Fatalf("unknown consent: err %v, runs %d; want it sent", err, runs)
					}
					return
				}
				if err == nil || !strings.Contains(err.Error(), c.want) || runs != 0 {
					t.Fatalf("err %v, runs %d; want a refusal naming %q and no send", err, runs, c.want)
				}
				if m := fetchPersonMessage(t, dbPath, "m-draft"); m == nil || m.Status != "draft" {
					t.Fatalf("the draft is %+v, want it still a draft", m)
				}
			})
		}
	}
}

// review approve --send and --send-plan leave a suppressed person in the
// queue and start nothing.
func TestPeopleReviewSendRefusesASuppressedPerson(t *testing.T) {
	for _, c := range []struct{ flags, want string }{
		{"consent = 'withdrawn'", "Sam withdrew consent"},
		{"suppressed = 1", "Sam is marked do-not-contact"},
		// Unknown consent passes the check and gets to the next one: this
		// profile has no dispatch workflow.
		{"consent = 'unknown'", "no workflow in this profile"},
	} {
		for _, flag := range []string{"--send", "--send-plan"} {
			cfg, db := newReviewCLITestDB(t)
			if _, err := db.DB.Exec(`UPDATE people SET ` + c.flags + ` WHERE id = 'p1'`); err != nil {
				t.Fatal(err)
			}
			_, err := runReview(t, cfg, "approve", "p1", flag)
			if err == nil || !strings.Contains(err.Error(), c.want) || category(t, db, "p1") != peoplereview.Pending {
				t.Fatalf("%s %s: %v, p1 is %q", c.flags, flag, err, category(t, db, "p1"))
			}
			if strings.Contains(err.Error(), "not sent") != (c.flags != "consent = 'unknown'") {
				t.Fatalf("%s %s: %v", c.flags, flag, err)
			}
		}
	}
}
