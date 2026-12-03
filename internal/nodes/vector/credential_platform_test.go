package vector

import (
	"context"
	"errors"
	"testing"

	"github.com/zalando/go-keyring"

	"github.com/monoes/mono-agent/internal/connections"
	"github.com/monoes/mono-agent/internal/testdb"
	"github.com/monoes/mono-agent/internal/vault"
	"github.com/monoes/mono-agent/internal/workflow"
)

// The inline embedding block of a step nobody approved takes only its provider's connection.
func TestNestedEmbeddingCredentialMustBeTheProviders(t *testing.T) {
	keyring.MockInit()
	db := testdb.Open(t).DB
	ctx := vault.ContextWithProfileID(vault.ContextWithDB(context.Background(), db), "default")
	if _, err := connections.NewManager(db); err != nil {
		t.Fatal(err)
	}
	conn := &connections.Connection{ProfileID: "default", Platform: "mistral", Method: connections.MethodAPIKey, Data: map[string]interface{}{"api_key": "k"}}
	if err := connections.NewStore(db).Save(ctx, conn); err != nil {
		t.Fatal(err)
	}
	cfg := map[string]interface{}{"credential_id": conn.ID}
	err := resolveNestedCredential(workflow.WithAIAuthored(ctx), cfg)
	if !errors.Is(err, connections.ErrPlatformMismatch) || cfg["api_key"] != nil {
		t.Fatalf("err = %v, config %v", err, cfg)
	}
	cfg["provider"] = "mistral"
	if err := resolveNestedCredential(workflow.WithAIAuthored(ctx), cfg); err != nil || cfg["api_key"] != "k" {
		t.Fatalf("its provider: %v, config %v", err, cfg)
	}
}
