package service

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/workflow"
)

// outlookServer is a Graph fake: a GET of a message answers msg, anything
// else an empty object.
func outlookServer(t *testing.T, msg string) *apiCapture {
	c := newAPICapture(t, func(r *http.Request) (int, string) {
		if r.Method == "GET" && strings.Contains(r.URL.Path, "/messages/") {
			return http.StatusOK, msg
		}
		return http.StatusAccepted, ``
	})
	c.point(t, &outlookGraphBaseURL, "/v1.0/me")
	return c
}

func TestOutlookReplyAndDraftSendRefuseSuppressedRecipients(t *testing.T) {
	const (
		una   = `{"emailAddress":{"address":"una@ok.example"}}`
		sam   = `{"emailAddress":{"name":"Sam","address":"sam@stop.example"}}`
		wanda = `{"emailAddress":{"address":"wanda@gone.example"}}`
	)
	cases := []struct {
		name, op string
		replyAll bool
		cc       string // the config's cc
		msg      string // the message or draft Graph returns
		want     string // the refusal, "" when it is sent
	}{
		{"draft to a withdrawn contact", "send_draft", false, "", `{"toRecipients":[` + wanda + `]}`, "Wanda Gone withdrew consent on 2026-11-30"},
		{"draft to a suppressed bcc", "send_draft", false, "", `{"toRecipients":[` + una + `],"bccRecipients":[` + sam + `]}`, "Sam Stop is marked do-not-contact"},
		{"draft to an unknown-consent contact", "send_draft", false, "", `{"toRecipients":[` + una + `]}`, ""},
		{"reply to an unsynced message from a suppressed sender", "reply", false, "", `{"from":` + sam + `}`, "Sam Stop is marked do-not-contact"},
		{"reply going to a suppressed Reply-To", "reply", false, "", `{"from":` + una + `,"replyTo":[` + sam + `]}`, "Sam Stop"},
		{"reply-all reaching a withdrawn cc", "reply", true, "", `{"from":` + una + `,"ccRecipients":[` + wanda + `]}`, "Wanda Gone"},
		{"plain reply leaves the original's cc out", "reply", false, "", `{"from":` + una + `,"ccRecipients":[` + wanda + `]}`, ""},
		{"reply adding a suppressed cc", "reply", false, "sam@stop.example", `{"from":` + una + `}`, "Sam Stop"},
		{"reply to an unknown-consent sender", "reply", true, "", `{"from":` + una + `,"toRecipients":[` + una + `]}`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := outlookServer(t, tc.msg)
			config := map[string]interface{}{
				"access_token": "tok", "operation": tc.op, "message_id": "m1", "reply_all": tc.replyAll, "body": "hi"}
			if tc.cc != "" {
				config["cc"] = tc.cc
			}
			_, err := (&OutlookMailNode{}).Execute(gmailPeopleCtx(t), workflow.NodeInput{}, config)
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

// Without People nothing is read before the send.
func TestOutlookReplyWithoutPeopleReadsNothing(t *testing.T) {
	c := outlookServer(t, `{}`)
	if _, err := (&OutlookMailNode{}).Execute(t.Context(), workflow.NodeInput{}, map[string]interface{}{
		"access_token": "tok", "operation": "reply", "message_id": "m1", "body": "hi"}); err != nil {
		t.Fatal(err)
	}
	if reqs := c.all(); len(reqs) != 1 || reqs[0].Method != "POST" {
		t.Fatalf("requests = %+v; want only the reply's POST", reqs)
	}
}
