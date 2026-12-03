package vector

import (
	"context"
	"fmt"

	"github.com/monoes/mono-agent/internal/connections"
	"github.com/monoes/mono-agent/internal/vault"
	"github.com/monoes/mono-agent/internal/workflow"
)

// resolveNestedCredential merges a saved connection into cfg when cfg holds
// a credential_id. The engine does this for a node's top-level config only;
// vector.store's nested "embedding" block needs the same treatment for the
// embedding provider's key. Values already set in cfg win over the
// connection's, mirroring how an explicit field overrides a credential.
//
// Without a database in ctx (unit tests, ad-hoc runs) the block is used as
// given.
func resolveNestedCredential(ctx context.Context, cfg map[string]interface{}) error {
	credID := str(cfg, "credential_id")
	if credID == "" {
		return nil
	}
	db := vault.DBFromContext(ctx)
	if db == nil {
		return nil
	}
	profile, perr := vault.ProfileIDFromContext(ctx)
	if perr != nil {
		return fmt.Errorf("embedding.credential_id %q: ran without a profile: %w", credID, perr)
	}
	conn, err := connections.NewStore(db).GetOrResolve(ctx, credID, profile)
	if err != nil {
		return fmt.Errorf("embedding.credential_id %q: %w", credID, err)
	}
	if conn == nil {
		return fmt.Errorf("embedding.credential_id %q: no such connection in this profile", credID)
	}
	// The block's own hosts, as the engine holds a node's top-level ones
	// (workflow.CheckDestinationKeys); written as they are is the engine's.
	name := conn.Label
	if name == "" {
		name = credID
	}
	use := &workflow.CredentialUse{Name: name, Platform: conn.Platform, Data: conn.Data}
	if err := workflow.CheckDestinationKeys(embedDestinations, use, !workflow.AIAuthoredFrom(ctx), cfg, cfg); err != nil {
		return fmt.Errorf("embedding.credential_id %q: %w", credID, err)
	}
	if workflow.AIAuthoredFrom(ctx) {
		if err := workflow.CheckCredentialPlatform(&EmbedNode{}, use, cfg); err != nil {
			return fmt.Errorf("embedding.credential_id %q: %w", credID, err)
		}
	}
	for k, v := range conn.Data {
		if _, set := cfg[k]; !set || cfg[k] == "" {
			cfg[k] = v
		}
	}
	return nil
}
