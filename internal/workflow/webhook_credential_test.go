package workflow

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/zalando/go-keyring"

	"github.com/monoes/mono-agent/internal/connections"
	"github.com/monoes/mono-agent/internal/testdb"
)

// vendorRecorder is a fake app API that keeps each request's Authorization.
func vendorRecorder(t *testing.T) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = append(got, r.Method+" "+r.Header.Get("Authorization"))
		mu.Unlock()
		_, _ = w.Write([]byte(`{"id":"h1","tag":"t","resource":{"uri":"` + "http://" + r.Host + `/webhook_subscriptions/h1"}}`))
	}))
	t.Cleanup(srv.Close)
	return srv, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), got...)
	}
}

// An agent-edited active workflow reaches the daemon's trigger reconcile
// unapproved: its webhook registrar gets no other service's connection, when
// it registers, checks, renews or removes a hook.
func TestUnapprovedAppWebhookNeverSendsAnotherPlatformsConnection(t *testing.T) {
	keyring.MockInit()
	typeform, typeformGot := vendorRecorder(t)
	calendly, calendlyGot := vendorRecorder(t)
	vendors := map[string]*HTTPRegistrar{"typeform": TypeformRegistrar(typeform.URL), "calendly": CalendlyRegistrar(calendly.URL)}
	hookIDs := map[string]string{"typeform": "h1", "calendly": calendly.URL + "/webhook_subscriptions/h1"}
	for name, r := range vendors {
		// Neither vendor expires hooks; a renew call lets the test see renewal send too.
		r.Lifetime, r.RenewCall = time.Hour, &HTTPCall{Method: http.MethodPatch, URL: r.Delete.URL}
		old := WebhookRegistrarFor(name)
		RegisterWebhookRegistrar(name, r)
		t.Cleanup(func() { RegisterWebhookRegistrar(name, old) })
	}
	db := testdb.Open(t).DB
	ctx := context.Background()
	if _, err := connections.NewManager(db); err != nil {
		t.Fatal(err)
	}
	save := func(platform string) string {
		c := &connections.Connection{ProfileID: "default", Platform: platform, Method: connections.MethodAPIKey,
			Data: map[string]interface{}{"access_token": platform + "-secret-value"}}
		if err := connections.NewStore(db).Save(ctx, c); err != nil {
			t.Fatal(err)
		}
		return c.ID
	}
	github := save("github")
	store := NewSQLiteWorkflowStore(db)
	eng := NewWorkflowEngineWithStore(store, db, &fakeScheduler{}, NewNodeTypeRegistry(), EngineConfig{ProfileID: "default"}, zerolog.Nop())
	t.Cleanup(func() { _ = eng.Stop() })

	workflowFor := func(app, credential string) *Workflow {
		wf := &Workflow{ID: "wf-" + app + "-" + credential[:8], Name: app, ProfileID: "default", Nodes: []WorkflowNode{{
			ID: "hook-" + app + "-" + credential[:8], Type: TriggerNodeTypeWebhook, Name: "Hook",
			Config: map[string]interface{}{"path": app + credential[:8], "register_with": app, "credential_id": credential,
				"public_url": "https://hooks.example.test", "register_config": map[string]interface{}{"form_id": "F1", "organization": "o", "events": []interface{}{"e"}}},
		}}}
		if err := store.CreateWorkflow(ctx, wf); err != nil {
			t.Fatal(err)
		}
		for i := range wf.Nodes {
			wf.Nodes[i].WorkflowID = wf.ID
			if err := wf.Nodes[i].MarshalConfig(); err != nil {
				t.Fatal(err)
			}
		}
		if err := store.SaveWorkflowNodes(ctx, wf.ID, wf.Nodes); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`UPDATE workflows SET is_active = 1 WHERE id = ?`, wf.ID); err != nil {
			t.Fatal(err)
		}
		if approved, err := operatorApproved(ctx, store, wf); err != nil || approved {
			t.Fatalf("the workflow must be unapproved: %v %v", approved, err)
		}
		return wf
	}

	for _, app := range []string{"typeform", "calendly"} {
		wf := workflowFor(app, github)
		// The daemon's path for a change made elsewhere.
		eng.reconcileTriggers(ctx)
		if msg := eng.TriggerFailures()[wf.ID]; msg == "" {
			t.Errorf("%s: the activation did not fail", app)
		}
		// A stored registration (made earlier, or tampered with) is not renewed or removed with it either.
		node := wf.Nodes[0]
		cfg := map[string]interface{}{"credential_id": github, "form_id": "F1", "tag": "t"}
		if err := eng.triggerMgr.appDeps().store.put(ctx, appWebhookRecord{WorkflowID: wf.ID, NodeID: node.ID, Registrar: app, HookID: hookIDs[app],
			URL: "https://hooks.example.test/webhook/x", Config: cfg, ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
		eng.triggerMgr.renewAppHook(ctx, &appHookState{name: app, workflowID: wf.ID, nodeID: node.ID, profileID: "default"}, time.Now())
		eng.triggerMgr.unregisterAppHook(&appHookState{name: app, workflowID: wf.ID, nodeID: node.ID, profileID: "default"})
	}
	if got := append(typeformGot(), calendlyGot()...); len(got) != 0 {
		t.Fatalf("a github connection reached a vendor: %q", got)
	}

	// The app's own connection registers.
	ok := workflowFor("typeform", save("typeform"))
	eng.reconcileTriggers(ctx)
	if got := typeformGot(); len(got) == 0 || got[len(got)-1] != "PUT Bearer typeform-secret-value" {
		t.Fatalf("typeform's own connection: %q, failures %v", got, eng.TriggerFailures()[ok.ID])
	}
}
