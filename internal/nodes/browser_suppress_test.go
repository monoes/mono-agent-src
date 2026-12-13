package nodes

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/action"
	"github.com/monoes/mono-agent/internal/testdb"
	"github.com/monoes/mono-agent/internal/vault"
	"github.com/monoes/mono-agent/internal/workflow"
)

// dmSource serves linkedin/send_dms as sendSource serves acme/send: one bot
// call per target. Only the social platforms' send actions are sends to the
// guard, so the test needs one of their names.
type dmSource struct{}

func (dmSource) Load(a, t string) ([]byte, error) {
	if a != "linkedin" || t != "send_dms" {
		return nil, fmt.Errorf("not found %s/%s", a, t)
	}
	return []byte(`{"actionType":"send_dms","automation":"linkedin","sideEffects":"message",
	  "steps":[{"id":"send","type":"call_bot_method","methodName":"send","args":["{{item.username}}"],
	    "sideEffect":true,"onError":{"action":"mark_failed"}}],
	  "loops":[{"id":"each","iterator":"selectedListItems","steps":["send"]}]}`), nil
}
func (dmSource) List() ([]string, error) { return []string{"linkedin/send_dms"}, nil }
func (dmSource) Package(string) action.PackageContext {
	return confirmedPkg{outPkg{native: "linkedin"}}
}

// suppressedCtx is a run's context over People where stop-me is marked
// do-not-contact, gone withdrew consent and una has unknown consent.
func suppressedCtx(t *testing.T) context.Context {
	t.Helper()
	db := testdb.Open(t).DB
	for _, q := range []string{
		`INSERT INTO people (id, profile_id, platform, platform_username, full_name, suppressed) VALUES ('s', 'default', 'LINKEDIN', 'stop-me', 'Sam Stop', 1)`,
		`INSERT INTO people (id, profile_id, platform, platform_username, full_name, consent, consent_at) VALUES ('w', 'default', 'LINKEDIN', 'gone', 'Wanda Gone', 'withdrawn', '2026-11-30')`,
		`INSERT INTO people (id, profile_id, platform, platform_username, full_name) VALUES ('u', 'default', 'LINKEDIN', 'una', 'Una Known')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	ctx := vault.ContextWithProfileID(vault.ContextWithDB(context.Background(), db), "default")
	return workflow.WithNodeState(ctx, nil)
}

func setupDMs(t *testing.T, bot *flakyBot) {
	t.Helper()
	setupSend(t, bot)
	action.SetDefSource(dmSource{})
}

// A DM run skips the suppressed and consent-withdrawn targets, says so in
// its output, and still messages the unknown-consent one.
func TestBrowserNodeSkipsSuppressedTargets(t *testing.T) {
	bot := &flakyBot{}
	setupDMs(t, bot)
	ctx := suppressedCtx(t)
	out, err := NewBrowserNode("linkedin", "send_dms").Execute(ctx, sendInput(), map[string]interface{}{
		"targets": []interface{}{"stop-me", "una", "https://www.linkedin.com/in/gone/"}, "message": "hi"})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !reflect.DeepEqual(bot.sent, []string{"una"}) {
		t.Fatalf("sent to %v, want una only", bot.sent)
	}
	if len(out) == 0 || len(out[0].Items) == 0 {
		t.Fatalf("outputs = %v", out)
	}
	skipped, _ := out[0].Items[0].JSON["skipped_recipients"].([]interface{})
	if len(skipped) != 2 || !strings.Contains(fmt.Sprint(skipped), "Sam Stop is marked do-not-contact") ||
		!strings.Contains(fmt.Sprint(skipped), "Wanda Gone withdrew consent on 2026-11-30") {
		t.Fatalf("skipped_recipients = %v", skipped)
	}
}

// With no one left to reach, nothing runs and the node fails for good.
func TestBrowserNodeRefusesWhenEveryTargetIsSuppressed(t *testing.T) {
	bot := &flakyBot{}
	setupDMs(t, bot)
	_, err := NewBrowserNode("linkedin", "send_dms").Execute(suppressedCtx(t), sendInput(), map[string]interface{}{
		"targets": []interface{}{"stop-me"}, "message": "hi"})
	var pe *workflow.PermanentError
	if err == nil || !errors.As(err, &pe) || !strings.Contains(err.Error(), "Sam Stop is marked do-not-contact") || len(bot.sent) != 0 {
		t.Fatalf("err = %v, sent = %v", err, bot.sent)
	}
}
