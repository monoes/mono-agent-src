package workflow

import (
	"context"
	"errors"
	"testing"

	"github.com/rs/zerolog"
	"github.com/zalando/go-keyring"

	"github.com/monoes/mono-agent/internal/connections"
	"github.com/monoes/mono-agent/internal/testdb"
	"github.com/monoes/mono-agent/internal/vault"
)

// A queue or database trigger of a workflow the user hasn't approved takes only its own service's connection.
func TestUnapprovedTriggerRefusesAnotherPlatformsConnection(t *testing.T) {
	keyring.MockInit()
	db := testdb.Open(t).DB
	ctx := vault.ContextWithProfileID(context.Background(), "default")
	if _, err := connections.NewManager(db); err != nil {
		t.Fatal(err)
	}
	save := func(platform string) string {
		c := &connections.Connection{ProfileID: "default", Platform: platform, Method: connections.MethodAPIKey, Data: map[string]interface{}{"access_token": "secret-value"}}
		if err := connections.NewStore(db).Save(ctx, c); err != nil {
			t.Fatal(err)
		}
		return c.ID
	}
	store := NewSQLiteWorkflowStore(db)
	eng := NewWorkflowEngineWithStore(store, db, nil, NewNodeTypeRegistry(), EngineConfig{ProfileID: "default"}, zerolog.Nop())
	t.Cleanup(func() { _ = eng.Stop() })
	wf := &Workflow{ID: "wf-unapproved", Name: "u", ProfileID: "default"}
	if err := store.CreateWorkflow(ctx, wf); err != nil {
		t.Fatal(err)
	}
	cfg, err := eng.ResolveTriggerCredentials(ctx, wf, "trigger.postgres", nil, map[string]interface{}{"credential_id": save("github")})
	if !errors.Is(err, connections.ErrPlatformMismatch) || cfg != nil {
		t.Fatalf("a github connection: %v, config %v", err, cfg)
	}
	if _, err := eng.ResolveTriggerCredentials(ctx, wf, "trigger.postgres", nil, map[string]interface{}{"credential_id": save("postgresql")}); err != nil {
		t.Fatalf("a postgresql connection: %v", err)
	}
}
