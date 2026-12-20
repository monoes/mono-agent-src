package hilsend

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/donotcontact"
	"github.com/monoes/mono-agent/internal/testdb"
	"github.com/monoes/mono-agent/internal/vault"
	"github.com/monoes/mono-agent/internal/workflow"
)

// suppressDB is a migrated database with s marked do-not-contact, w with
// consent withdrawn and u with unknown consent.
func suppressDB(t *testing.T) (*sql.DB, context.Context) {
	t.Helper()
	db := testdb.Open(t).DB
	for _, q := range []string{
		`INSERT INTO people (id, profile_id, platform, platform_username, full_name, emails, phones, profile_url, suppressed)
			VALUES ('s', 'default', 'LINKEDIN', 'stop-me', 'Sam Stop', '["sam@stop.example"]', '["+49 30 1111111"]', 'https://www.linkedin.com/in/stop-me/', 1)`,
		`INSERT INTO people (id, profile_id, platform, platform_username, full_name, emails, consent, consent_at)
			VALUES ('w', 'default', 'GENERIC', 'wanda@gone.example', 'Wanda Gone', '["wanda@gone.example"]', 'withdrawn', '2026-11-30T09:00:00Z')`,
		`INSERT INTO people (id, profile_id, platform, platform_username, full_name, emails, phones)
			VALUES ('u', 'default', 'LINKEDIN', 'una', 'Una Known', '["una@ok.example"]', '["+49 30 2222222"]')`,
		`INSERT INTO people (id, profile_id, platform, platform_username, full_name, consent) VALUES ('t', 'default', 'TELEGRAM', '424242', 'Tess Gone', 'withdrawn')`,
		`INSERT INTO people (id, profile_id, platform, platform_username, full_name, external_id, suppressed) VALUES ('t2', 'default', 'TELEGRAM', 'tobias_t', 'Tobi Stop', '555001', 1)`,
		`INSERT INTO person_messages (id, person_id, source, external_id, profile_id) VALUES ('m1', 'w', 'outlook', 'graph-w', 'default')`,
		`INSERT INTO person_messages (id, person_id, source, external_id, profile_id) VALUES ('m2', 'u', 'outlook', 'graph-u', 'default')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	return db, vault.ContextWithProfileID(vault.ContextWithDB(context.Background(), db), "default")
}

// refused asserts Guard refused the send with a permanent error naming want.
func refused(t *testing.T, out []workflow.NodeOutput, handled bool, err error, want string) {
	t.Helper()
	var re *donotcontact.RefusalError
	var pe *workflow.PermanentError
	if !handled || out != nil || err == nil || !errors.As(err, &re) || !errors.As(err, &pe) || !strings.Contains(err.Error(), want) {
		t.Fatalf("Guard = %v handled=%v err=%v, want a permanent refusal naming %q", out, handled, err, want)
	}
}

// The operator's own sends are checked too: every address of an email, a
// reply by the message it answers, a phone number, a DM's target.
func TestGuardRefusesTheOperatorsSendToASuppressedPerson(t *testing.T) {
	asOperator(t)
	_, ctx := suppressDB(t)
	cases := []struct {
		node   string
		config map[string]interface{}
		want   string // "" = goes through
	}{
		{"comm.email_send", map[string]interface{}{"to": "Sam <sam@stop.example>", "subject": "s", "body": "b"}, "Sam Stop is marked do-not-contact"},
		{"comm.email_send", map[string]interface{}{"to": "una@ok.example", "cc": []interface{}{"WANDA@gone.example"}, "subject": "s", "body": "b"},
			"Wanda Gone withdrew consent on 2026-11-30"},
		{"comm.email_send", map[string]interface{}{"to": "una@ok.example", "bcc": "x@y.example; sam@stop.example", "subject": "s", "body": "b"}, "Sam Stop"},
		{"comm.email_send", map[string]interface{}{"to": "una@ok.example, new@other.example", "subject": "s", "body": "b"}, ""},
		{"service.gmail", map[string]interface{}{"operation": "send_message", "to": "wanda@gone.example", "body": "b"}, "Wanda Gone withdrew consent"},
		{"service.outlook_mail", map[string]interface{}{"operation": "send_message", "to": "una@ok.example", "body": "b"}, ""},
		{"service.outlook_mail", map[string]interface{}{"operation": "reply", "message_id": "graph-w", "body": "b"}, "Wanda Gone withdrew consent"},
		{"service.outlook_mail", map[string]interface{}{"operation": "send_draft", "message_id": "graph-w"}, "Wanda Gone"},
		{"service.outlook_mail", map[string]interface{}{"operation": "reply", "message_id": "graph-u", "body": "b"}, ""},
		{"service.outlook_mail", map[string]interface{}{"operation": "reply", "message_id": "graph-u", "cc": "sam@stop.example", "body": "b"}, "Sam Stop"},
		{"comm.outlook_send", map[string]interface{}{"to": "sam@stop.example", "body": "b"}, "Sam Stop"},
		{"comm.twilio", map[string]interface{}{"operation": "send_sms", "to": "+49 (30) 111-1111", "body": "b"}, "Sam Stop"},
		{"comm.twilio", map[string]interface{}{"operation": "send_sms", "to": "+49 30 2222222", "body": "b"}, ""},
		{"comm.whatsapp", map[string]interface{}{"operation": "send_message", "to": "+4930 111 1111", "message": "b"}, "Sam Stop"},
		{"comm.whatsapp", map[string]interface{}{"operation": "send_message", "to": "+49302222222", "message": "b"}, ""},
		{"comm.telegram", map[string]interface{}{"operation": "send_message", "chat_id": "424242", "text": "b"}, "Tess Gone withdrew consent"},
		{"comm.telegram", map[string]interface{}{"operation": "send_message", "chat_id": "777", "text": "b"}, ""},
		// The chat id is the stored Telegram id, not the username.
		{"comm.telegram", map[string]interface{}{"operation": "send_message", "chat_id": "555001", "text": "b"}, "Tobi Stop"},
		{"comm.telegram", map[string]interface{}{"operation": "send_message", "chat_id": "555002", "text": "b"}, ""},
		// A public post names no one, whatever its input says.
		{"linkedin.publish_post", map[string]interface{}{"targets": []interface{}{"stop-me"}, "message": "hi"}, ""},
		{"linkedin.send_dms", map[string]interface{}{"targets": []interface{}{"https://www.linkedin.com/in/stop-me/"}, "message": "hi"}, "Sam Stop"},
		{"linkedin.send_dms", map[string]interface{}{"targets": []interface{}{map[string]interface{}{"personId": "w"}}, "message": "hi"}, "Wanda Gone"},
		{"linkedin.send_dms", map[string]interface{}{"targets": []interface{}{"una"}, "message": "hi"}, ""},
		// Someone left to reach: the node runs and drops the others itself.
		{"linkedin.send_dms", map[string]interface{}{"targets": []interface{}{"stop-me", "una"}, "message": "hi"}, ""},
	}
	for _, c := range cases {
		out, handled, err := Guard(ctx, c.node, workflow.NodeInput{}, c.config)
		if c.want == "" {
			if handled || err != nil {
				t.Errorf("%s %v: Guard = %v %v %v, want it to go through", c.node, c.config, out, handled, err)
			}
			continue
		}
		refused(t, out, handled, err, c.want)
	}
}

// An agent's send to a suppressed person gets no card; one to an unknown-
// consent contact still waits for approval as before.
func TestGuardGivesAnAgentNoCardForASuppressedPerson(t *testing.T) {
	asAgent(t)
	db, ctx := suppressDB(t)
	out, handled, err := Guard(ctx, "comm.email_send", workflow.NodeInput{}, map[string]interface{}{"to": "sam@stop.example", "subject": "s", "body": "b"})
	refused(t, out, handled, err, "Sam Stop is marked do-not-contact")

	out, handled, err = Guard(ctx, "comm.email_send", workflow.NodeInput{}, map[string]interface{}{"to": "una@ok.example", "subject": "s", "body": "b"})
	if !handled || err != nil || len(out) != 1 || out[0].Items[0].JSON["pending"] != true {
		t.Fatalf("an unknown-consent contact: %v %v %v", out, handled, err)
	}

	out, handled, err = Guard(ctx, "linkedin.send_dms", workflow.NodeInput{}, map[string]interface{}{
		"selectedListItems": []interface{}{"https://www.linkedin.com/in/stop-me/", "https://www.linkedin.com/in/una/"}, "message": "hi"})
	if !handled || err != nil || len(out) != 1 || len(out[0].Items) != 2 {
		t.Fatalf("a list with one suppressed target: %v %v %v", out, handled, err)
	}
	skip, card := out[0].Items[0].JSON, out[0].Items[1].JSON
	if skip["skipped"] != true || !strings.Contains(skip["message"].(string), "Sam Stop is marked do-not-contact") || card["pending"] != true || card["recipient"] != "una" {
		t.Fatalf("items = %v / %v", skip, card)
	}
	var cards int
	if err := db.QueryRow(`SELECT COUNT(*) FROM hil_pending`).Scan(&cards); err != nil || cards != 2 {
		t.Fatalf("cards = %d (%v), want the email's and una's", cards, err)
	}
}

// A card approved before the person was suppressed is refused when it runs.
func TestGuardRefusesAnApprovedSendToSomeoneSuppressedSince(t *testing.T) {
	asOperator(t)
	db, ctx := suppressDB(t)
	t.Setenv(EnvApprovalID, "card-1")
	t.Setenv(EnvApprovalProof, "proof")
	if _, err := db.Exec(`UPDATE people SET suppressed = 1 WHERE id = 'u'`); err != nil {
		t.Fatal(err)
	}
	out, handled, err := Guard(ctx, "comm.email_send", workflow.NodeInput{}, map[string]interface{}{"to": "una@ok.example", "subject": "s", "body": "b"})
	refused(t, out, handled, err, "Una Known is marked do-not-contact")
}

func TestDropSuppressedTargets(t *testing.T) {
	_, ctx := suppressDB(t)
	targets := []interface{}{"https://www.linkedin.com/in/stop-me/", map[string]interface{}{"username": "una"}, map[string]interface{}{"person_id": "w"}}
	kept, skipped, err := DropSuppressedTargets(ctx, "linkedin.send_dms", map[string]interface{}{}, targets)
	if err != nil || len(kept) != 1 || len(skipped) != 2 {
		t.Fatalf("kept %v skipped %v err %v", kept, skipped, err)
	}
	if skipped[0].Reason != "Sam Stop is marked do-not-contact" || skipped[1].Reason != "Wanda Gone withdrew consent on 2026-11-30" {
		t.Fatalf("reasons = %+v", skipped)
	}
	// A node that sends nothing keeps its targets.
	kept, skipped, err = DropSuppressedTargets(ctx, "linkedin.scrape_profile_info", map[string]interface{}{}, targets)
	if err != nil || len(kept) != 3 || len(skipped) != 0 {
		t.Fatalf("a read: kept %v skipped %v err %v", kept, skipped, err)
	}
}

// People exist but no profile says whose: nothing can be cleared, so the
// send is refused.
func TestGuardRefusesWithoutAProfile(t *testing.T) {
	asOperator(t)
	db, _ := suppressDB(t)
	out, handled, err := Guard(vault.ContextWithDB(context.Background(), db), "comm.email_send", workflow.NodeInput{},
		map[string]interface{}{"to": "una@ok.example", "subject": "s", "body": "b"})
	var pe *workflow.PermanentError
	if !handled || out != nil || !errors.As(err, &pe) || !strings.Contains(err.Error(), "without a profile") {
		t.Fatalf("Guard = %v %v %v", out, handled, err)
	}
}
