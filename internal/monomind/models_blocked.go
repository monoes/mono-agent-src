package monomind

import (
	"context"
	"slices"
	"strings"
)

// ErrModelBlocked is `agent exec`'s error code for a model monomind never
// runs. An older monomind sends "unsafe" with "is blocked" in the message.
const ErrModelBlocked = "model-blocked"

// filteredModel is an entry of `agent models`' "filtered" (protocol rev 37):
// a model the listing left out, by its id or an alias such as "fable".
type filteredModel struct {
	ID         string `json:"id"`
	ResolvedID string `json:"resolved_id"`
	Reason     string `json:"reason"` // "blocked" or "superseded"
}

// isBlocked reports whether one of filtered blocks the model named by any of
// names. Both sides are compared by blockKey: monomind may name a blocked
// model by an alias or by one of its ids.
func isBlocked(runtimeID string, filtered []filteredModel, names ...string) bool {
	return slices.ContainsFunc(filtered, func(f filteredModel) bool {
		return f.Reason == "blocked" && slices.ContainsFunc(names, func(name string) bool {
			key := blockKey(runtimeID, name)
			return key != "" && (key == blockKey(runtimeID, f.ID) || key == blockKey(runtimeID, f.ResolvedID))
		})
	})
}

// blockKey is what a block covers: the model's family, for any case, version,
// alias or [1m] form of its name. A name with no known family is only itself.
func blockKey(runtimeID, name string) string {
	return ModelFamily(runtimeID, strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), "[1m]"))
}

// withoutBlocked drops the models filtered blocks, so a built-in list never
// offers one back.
func withoutBlocked(runtimeID string, models []RuntimeModel, filtered []filteredModel) []RuntimeModel {
	if len(filtered) == 0 {
		return models
	}
	return slices.DeleteFunc(slices.Clone(models), func(m RuntimeModel) bool {
		return isBlocked(runtimeID, filtered, m.ID, m.ResolvedID)
	})
}

// ModelBlocked reports whether monomind's model list says it blocks model.
// false when it cannot tell (no agent models, or a listing that failed).
func ModelBlocked(ctx context.Context, runtimeID, model string) bool {
	if set, err := Capabilities(ctx); err != nil || !set.Has(CapAgentModels) {
		return false
	}
	_, _, filtered, err := listAgentModels(ctx, runtimeID)
	return err == nil && isBlocked(runtimeID, filtered, model)
}
