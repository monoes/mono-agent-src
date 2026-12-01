package workflow

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/rs/zerolog"
)

// In a run nobody approved a saved connection goes only over a verified
// certificate, whether the step or the connection turns the check off.
func TestUnapprovedCredentialNeedsAVerifiedCertificate(t *testing.T) {
	data := map[string]interface{}{"base_url": "https://api.example.com"}
	use := &CredentialUse{Name: "conn", Platform: "generic_api", Data: data}
	for name, c := range map[string]struct {
		config, data map[string]interface{}
		refused      bool
	}{
		"nothing":           {config: map[string]interface{}{}},
		"off":               {config: map[string]interface{}{"allow_unauthorized_certs": false, "reject_unauthorized": true}},
		"empty":             {config: map[string]interface{}{"allow_unauthorized_certs": ""}},
		"the step's flag":   {config: map[string]interface{}{"allow_unauthorized_certs": true}, refused: true},
		"as text":           {config: map[string]interface{}{"allow_unauthorized_certs": " TRUE "}, refused: true},
		"unreadable text":   {config: map[string]interface{}{"allow_unauthorized_certs": "yes"}, refused: true},
		"a number":          {config: map[string]interface{}{"allow_unauthorized_certs": float64(1)}, refused: true},
		"reject false":      {config: map[string]interface{}{"reject_unauthorized": false}, refused: true},
		"reject false text": {config: map[string]interface{}{"reject_unauthorized": "false"}, refused: true},
		"the connection's":  {config: map[string]interface{}{"allow_unauthorized_certs": false}, data: map[string]interface{}{"allow_unauthorized_certs": "true"}, refused: true},
	} {
		u := *use
		if c.data != nil {
			u.Data = c.data
		}
		err := CheckCredentialDestinations(typeOnly("trigger.webhook"), &u, false, c.config, c.config)
		if got := err != nil; got != c.refused {
			t.Errorf("%s: %v, want refused %v", name, err, c.refused)
		} else if c.refused && (!errors.Is(err, ErrCredentialDestination) || !strings.Contains(err.Error(), "certificate")) {
			t.Errorf("%s: %v, want the certificate refusal", name, err)
		}
		if err := CheckCredentialDestinations(typeOnly("trigger.webhook"), &u, true, c.config, c.config); err != nil {
			t.Errorf("%s, approved: %v", name, err)
		}
		if err := CheckCredentialDestinations(typeOnly("trigger.webhook"), nil, false, c.config, c.config); err != nil {
			t.Errorf("%s, no connection: %v", name, err)
		}
	}
}

// A queue trigger and an app webhook of a workflow the user hasn't approved are
// held to it too.
func TestUnapprovedTriggerAndWebhookNeedAVerifiedCertificate(t *testing.T) {
	f := newCredHostFixture(t)
	e := &WorkflowEngine{store: f.store, connStore: f.conns, logger: zerolog.Nop()}
	wf := &Workflow{ID: "wf-tls", Name: "tls", ProfileID: "default", Nodes: []WorkflowNode{{ID: "wf-tls-k", WorkflowID: "wf-tls", Type: "trigger.webhook", Name: "Hook",
		Config: map[string]interface{}{"credential_id": f.token, "allow_unauthorized_certs": true}}}}
	createSQLWorkflow(t, f.store, wf)
	resolve := func() error {
		_, err := e.ResolveTriggerCredentials(f.ctx, wf, "trigger.webhook", nil, map[string]interface{}{"credential_id": f.token, "allow_unauthorized_certs": true})
		return err
	}
	if err := resolve(); !errors.Is(err, ErrCredentialDestination) {
		t.Errorf("a trigger of a workflow the user hasn't approved: %v", err)
	}
	if err := f.store.ApproveDefinition(f.ctx, wf.ID); err != nil {
		t.Fatal(err)
	}
	if err := resolve(); err != nil {
		t.Errorf("the user's own trigger: %v", err)
	}

	tm := &TriggerManager{apps: appWebhookDeps{resolve: func(context.Context, string, string) (map[string]interface{}, error) {
		return map[string]interface{}{"credential_platform": "typeform", "allow_unauthorized_certs": "true"}, nil
	}}}
	cfg := map[string]interface{}{"credential_id": "c"}
	if _, err := tm.withCredential(f.ctx, "default", "typeform", false, cfg); !errors.Is(err, ErrCredentialDestination) {
		t.Errorf("a webhook of a workflow the user hasn't approved: %v", err)
	}
	if _, err := tm.withCredential(f.ctx, "default", "typeform", true, cfg); err != nil {
		t.Errorf("the user's own webhook: %v", err)
	}
}
