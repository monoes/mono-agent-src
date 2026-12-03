package workflow

import (
	"context"
	"fmt"
	"strings"

	"github.com/monoes/mono-agent/internal/connections"
)

// Which saved connections a step may carry. A step sends the connection it
// names to its node's service, so a step nobody approved (an AI's own step,
// or one of a workflow the user never approved) takes only a connection of
// that service. (CheckCredentialDestinations holds the hosts a config can
// set; a node with a fixed or default host needs this too.)

// CredentialPlatforms is implemented by an executor that says itself which
// connections it takes, from its package or its config.
type CredentialPlatforms interface {
	TakesCredentialPlatform(config map[string]interface{}, platform string) bool
}

// extraCredentialPlatforms are the node types whose schema names no platform
// but which use a connection of one; "" takes any, as nothing is sent (a
// webhook's credential checks the requests that arrive).
var extraCredentialPlatforms = map[string]string{
	"core.evaluation":    "google_sheets",
	"trigger.evaluation": "google_sheets",
	"trigger.webhook":    "",
}

// typeOnly stands for a node type with no executor (a trigger).
type typeOnly string

func (t typeOnly) Type() string { return string(t) }
func (t typeOnly) Execute(context.Context, NodeInput, map[string]interface{}) ([]NodeOutput, error) {
	return nil, fmt.Errorf("%s has no executor", string(t))
}

// CheckCredentialPlatform refuses use for executor unless the node takes a
// connection of use's platform:
//   - the executor says so (CredentialPlatforms), or the connection names the
//     host the node would send to (the destination checks then hold it there);
//   - else the platform of the node's schema, or its umbrella;
//   - else, for a node whose schema names no platform connections know, one
//     whose config decides the host (CredentialDestinations, no default host);
//   - else a service./comm. node's own name (service.openrouter).
//
// Any other node takes no connection.
func CheckCredentialPlatform(executor NodeExecutor, use *CredentialUse, config map[string]interface{}) error {
	if use == nil || executor == nil {
		return nil
	}
	nodeType := executor.Type()
	refused := fmt.Errorf("%s takes no %s connection, which is %q's platform: in a workflow you haven't approved, or a step an AI runs on its own, %w (%w)",
		nodeType, use.Platform, use.Name, connections.ErrPlatformMismatch, ErrCredentialDestination)
	destinations, hasDestinations := executor.(CredentialDestinations)
	if own, ok := executor.(CredentialPlatforms); ok {
		if own.TakesCredentialPlatform(config, use.Platform) || (hasDestinations && namesHost(destinations, use)) {
			return nil
		}
		return refused
	}
	if platform, ok := extraCredentialPlatforms[nodeType]; ok {
		if platform == "" || connections.Serves(use.Platform, platform) {
			return nil
		}
		return refused
	}
	if schema, err := LoadDefaultSchema(nodeType); err == nil && schema.CredentialPlatform != nil && *schema.CredentialPlatform != "" {
		if _, known := connections.Get(*schema.CredentialPlatform); known {
			if connections.Serves(use.Platform, *schema.CredentialPlatform) {
				return nil
			}
			return refused
		}
	}
	if hasDestinations && len(destinations.CredentialDestinationKeys()) > 0 {
		return nil
	}
	if prefix, name, ok := strings.Cut(nodeType, "."); ok && (prefix == "service" || prefix == "comm") && connections.Serves(use.Platform, name) {
		return nil
	}
	return refused
}

// namesHost reports whether use's connection names the host of the node's
// first destination group (its URL), which then replaces the node's default.
func namesHost(d CredentialDestinations, use *CredentialUse) bool {
	groups := d.CredentialDestinationKeys()
	if len(groups) == 0 {
		return false
	}
	for _, k := range groups[0] {
		if len(destinationsOf(use.Data[k])) > 0 {
			return true
		}
	}
	return false
}
