package desktopctl

import (
	"encoding/json"
	"strings"
)

// IsDesktopItem reports whether a hil_pending node_config is a desktop control
// item. Only the user decides those.
func IsDesktopItem(nodeConfig string) bool {
	var c struct {
		Kind string `json:"kind"`
	}
	return json.Unmarshal([]byte(nodeConfig), &c) == nil && strings.HasPrefix(c.Kind, ItemKindPrefix)
}
