package service

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/testdb"
	"github.com/monoes/mono-agent/internal/vault"
	"github.com/monoes/mono-agent/internal/workflow"
)

// gmailPeopleCtx is a run's context over People where sam@stop.example is
// marked do-not-contact, wanda@gone.example withdrew consent and
// una@ok.example has unknown consent.
func gmailPeopleCtx(t *testing.T) context.Context {
	t.Helper()
	db := testdb.Open(t).DB
	for _, q := range []string{
		`INSERT INTO people (id, profile_id, platform, platform_username, full_name, emails, suppressed) VALUES ('s', 'default', 'GENERIC', 's', 'Sam Stop', '["sam@stop.example"]', 1)`,
		`INSERT INTO people (id, profile_id, platform, platform_username, full_name, emails, consent, consent_at) VALUES ('w', 'default', 'GENERIC', 'w', 'Wanda Gone', '["wanda@gone.example"]', 'withdrawn', '2026-11-30')`,
		`INSERT INTO people (id, profile_id, platform, platform_username, full_name, emails) VALUES ('u', 'default', 'GENERIC', 'u', 'Una Known', '["una@ok.example"]')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return vault.ContextWithProfileID(vault.ContextWithDB(context.Background(), db), "default")
}

// gmailServer answers a message's and a draft's metadata with headers, and
// everything else with an id.
func gmailServer(t *testing.T, headers string) *apiCapture {
	c := newAPICapture(t, func(r *http.Request) (int, string) {
		switch {
		case r.Method == "GET" && strings.Contains(r.URL.Path, "/messages/"):
			return http.StatusOK, `{"id":"orig","threadId":"t1","payload":{"headers":` + headers + `}}`
		case r.Method == "GET" && strings.Contains(r.URL.Path, "/drafts/"):
			return http.StatusOK, `{"id":"d1","message":{"payload":{"headers":` + headers + `}}}`
		case r.Method == "GET":
			return http.StatusOK, `{"emailAddress":"me@x.example"}`
		}
		return http.StatusOK, `{"id":"sent_1"}`
	})
	c.point(t, &gmailBaseURL, "/gmail/v1/users/me")
	return c
}

func posted(c *apiCapture) int {
	n := 0
	for _, r := range c.all() {
		if r.Method == "POST" {
			n++
		}
	}
	return n
}

func TestGmailReplyAndDraftSendRefuseSuppressedRecipients(t *testing.T) {
	cases := []struct {
		name, op, headers, want string
	}{
		{"reply to a suppressed sender", "reply", `[{"name":"From","value":"Sam <sam@stop.example>"}]`, "Sam Stop is marked do-not-contact"},
		{"reply-all reaching a withdrawn cc", "reply", `[{"name":"From","value":"una@ok.example"},{"name":"Cc","value":"wanda@gone.example"}]`, "Wanda Gone withdrew consent on 2026-11-30"},
		{"reply to an unknown-consent sender", "reply", `[{"name":"From","value":"una@ok.example"}]`, ""},
		{"draft to a suppressed bcc", "send_draft", `[{"name":"To","value":"una@ok.example"},{"name":"Bcc","value":"sam@stop.example"}]`, "Sam Stop"},
		{"draft to an unknown-consent contact", "send_draft", `[{"name":"To","value":"una@ok.example"}]`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := gmailServer(t, tc.headers)
			_, err := (&GmailNode{}).Execute(gmailPeopleCtx(t), workflow.NodeInput{}, map[string]interface{}{
				"access_token": "ya29", "operation": tc.op, "message_id": "m1", "reply_all": true, "body": "hi"})
			if tc.want == "" {
				if err != nil || posted(c) != 1 {
					t.Fatalf("err = %v, posts = %d; want it sent", err, posted(c))
				}
				return
			}
			var pe *workflow.PermanentError
			if err == nil || !errors.As(err, &pe) || !strings.Contains(err.Error(), tc.want) || posted(c) != 0 {
				t.Fatalf("err = %v, posts = %d; want a refusal naming %q and nothing sent", err, posted(c), tc.want)
			}
		})
	}
}
