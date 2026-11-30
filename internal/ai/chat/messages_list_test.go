package chat

import (
	"strings"
	"testing"
)

// list_messages filters and pages, and names the sender with a snippet.
func TestListMessagesFiltersAndPages(t *testing.T) {
	db := newMonoagentTestDB(t)
	seedPerson(t, db, "p-ada")
	seedPerson(t, db, "p-bob")
	add := func(id, person, direction, status, subject, body, sentAt string) {
		t.Helper()
		if _, err := db.DB.Exec(`INSERT INTO person_messages (id, person_id, source, external_id, direction, sender, subject, body, status, sent_at, profile_id, created_at, metadata)
			VALUES (?, ?, 'outlook', ?, ?, 'sender@example.test', ?, ?, ?, ?, 'default', ?, '{"attachments":[{"filename":"cv.pdf","path":"/files/cv.pdf","size_bytes":3}]}')`,
			id, person, id, direction, subject, body, status, sentAt, sentAt); err != nil {
			t.Fatal(err)
		}
	}
	add("m1", "p-ada", "inbound", "sent", "Invoice", "please PAY "+strings.Repeat("x", 400), "2026-11-01T10:00:00Z")
	add("m2", "p-ada", "outbound", "pending_approval", "Re: Invoice", "paid", "2026-11-10T10:00:00Z")
	add("m3", "p-bob", "inbound", "sent", "Lunch", "noon?", "2026-11-20T10:00:00Z")
	mt := NewMonoagentTools(db.DB, "", "default")

	list := func(args string) (ids []string, truncated bool, first messageSummary) {
		t.Helper()
		out, err := mt.Execute("list_messages", args)
		if err != nil {
			t.Fatalf("%s: %v", args, err)
		}
		if !strings.HasPrefix(out, untrustedOpen) {
			t.Fatalf("not fenced: %s", out)
		}
		var res struct {
			Messages  []messageSummary `json:"messages"`
			Truncated bool             `json:"truncated"`
		}
		mustJSON(t, out, &res)
		for _, m := range res.Messages {
			ids = append(ids, m.ID)
		}
		if len(res.Messages) > 0 {
			first = res.Messages[0]
		}
		return ids, res.Truncated, first
	}
	for _, c := range []struct {
		args, want string
		truncated  bool
	}{
		{`{}`, "m3 m2 m1", false},
		{`{"limit":1}`, "m3", true},
		{`{"limit":1,"offset":2}`, "m1", false},
		{`{"unread":true}`, "m3 m1", false},
		{`{"direction":"outbound"}`, "m2", false},
		{`{"status":"pending_approval"}`, "m2", false},
		{`{"search":"pay "}`, "m1", false},
		{`{"since":"2026-11-10"}`, "m3 m2", false},
		{`{"person_id":"p-ada","unread":true}`, "m1", false},
		{`{"source":"gmail"}`, "", false},
	} {
		ids, truncated, _ := list(c.args)
		if strings.Join(ids, " ") != c.want || truncated != c.truncated {
			t.Errorf("%s = %v (truncated %v), want %q %v", c.args, ids, truncated, c.want, c.truncated)
		}
	}
	_, _, m := list(`{"search":"invoice","direction":"inbound"}`)
	if m.Sender != "sender@example.test" || m.PersonName != "u-p-ada" || !m.Unread || m.SentAt != "2026-11-01T10:00:00Z" || len(m.Snippet) > messageSnippetRunes+3 {
		t.Errorf("summary = %+v", m)
	}
	if _, err := mt.Execute("list_messages", `{"since":"yesterday"}`); err == nil {
		t.Error("an unreadable since was accepted")
	}
	out, err := mt.Execute("get_message", `{"message_id":"m1"}`)
	if err != nil || !strings.Contains(out, `"/files/cv.pdf"`) || !strings.Contains(out, `"sender":"sender@example.test"`) {
		t.Errorf("get_message = %s, %v", out, err)
	}
	other := NewMonoagentTools(db.DB, "", "another-profile")
	if out, err := other.Execute("list_messages", `{}`); err != nil || strings.Contains(out, `"m1"`) {
		t.Errorf("another profile sees %s (%v)", out, err)
	}
}
