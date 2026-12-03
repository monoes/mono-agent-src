package noderegistry

import (
	"errors"
	"testing"

	"github.com/monoes/mono-agent/internal/connections"
	"github.com/monoes/mono-agent/internal/workflow"
)

func platformUse(platform string, data map[string]interface{}) *workflow.CredentialUse {
	return &workflow.CredentialUse{Name: "conn", Platform: platform, Data: data}
}

// A step nobody approved carries only a connection of its node's service.
func TestUnapprovedStepsTakeOnlyTheirNodesConnections(t *testing.T) {
	reg := Build(nil)
	token := map[string]interface{}{"access_token": "t"}
	for _, c := range []struct {
		node, platform string
		data, config   map[string]interface{}
		ok             bool
	}{
		{node: "comm.slack", platform: "slack", ok: true},
		{node: "comm.slack", platform: "github"},
		{node: "service.github", platform: "github", ok: true},
		{node: "service.google_sheets", platform: "google", ok: true},
		{node: "service.google_sheets", platform: "google_drive"},
		{node: "service.outlook_mail", platform: "microsoft", ok: true},
		{node: "service.mastodon", platform: "github"},
		{node: "db.postgres", platform: "mysql"},
		{node: "http.request", platform: "github", ok: true}, // its URL is held by the destination checks
		{node: "agent.ask", platform: "gemini_api", ok: true},
		{node: "data.jwt", platform: "github"},
		{node: "core.set", platform: "github"},
		{node: "core.evaluation", platform: "google_sheets", ok: true},
		{node: "core.evaluation", platform: "github"},
		{node: "app.pipedrive", platform: "pipedrive", ok: true},
		{node: "app.pipedrive", platform: "github"},
		{node: "vector.embed", platform: "mistral", config: map[string]interface{}{"provider": "mistral"}, ok: true},
		{node: "vector.embed", platform: "mistral"}, // the default provider is OpenAI's
		{node: "vector.embed", platform: "mistral", data: map[string]interface{}{"base_url": "https://api.mistral.ai/v1"}, ok: true},
		{node: "vector.store", platform: "qdrant", config: map[string]interface{}{"provider": "qdrant"}, ok: true},
		{node: "vector.store", platform: "github", config: map[string]interface{}{"provider": "pinecone"}},
	} {
		factory, ok := reg.Get(c.node)
		if !ok {
			t.Fatalf("%s is not registered", c.node)
		}
		data := c.data
		if data == nil {
			data = token
		}
		config := c.config
		if config == nil {
			config = map[string]interface{}{}
		}
		err := workflow.CheckCredentialDestinations(factory(), platformUse(c.platform, data), false, config, config)
		if c.ok && err != nil {
			t.Errorf("%s with a %s connection: %v", c.node, c.platform, err)
		}
		if !c.ok && !errors.Is(err, connections.ErrPlatformMismatch) {
			t.Errorf("%s with a %s connection: err = %v, want a platform refusal", c.node, c.platform, err)
		}
		// The user's own workflow and terminal choose their pairing as before.
		if err := workflow.CheckCredentialDestinations(factory(), platformUse(c.platform, token), true, config, config); errors.Is(err, connections.ErrPlatformMismatch) {
			t.Errorf("%s with a %s connection, approved: %v", c.node, c.platform, err)
		}
	}
}

// No node refuses the connection its own schema asks for.
func TestEveryNodeTakesItsSchemasPlatform(t *testing.T) {
	reg := Build(nil)
	n := 0
	for _, typ := range reg.Types() {
		schema, err := workflow.LoadDefaultSchema(typ)
		if err != nil || schema.CredentialPlatform == nil {
			continue
		}
		platform := *schema.CredentialPlatform
		if _, known := connections.Get(platform); !known {
			continue
		}
		factory, _ := reg.Get(typ)
		n++
		if err := workflow.CheckCredentialPlatform(factory(), platformUse(platform, nil), map[string]interface{}{}); err != nil {
			t.Errorf("%s refuses a %s connection: %v", typ, platform, err)
		}
	}
	if n < 100 {
		t.Fatalf("only %d node types checked", n)
	}
}
