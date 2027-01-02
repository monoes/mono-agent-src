package main

import (
	"strings"
	"testing"
)

// The desktop helper and the desktop VM know no account: what stops a locked
// one is the CLI gate on the commands that open or reach them (the doors
// inventory of internal/accountdoor names this test).
func TestDesktopDoorsAreGated(t *testing.T) {
	root := newProbeRootCmd()
	applyClassification(root)
	for _, args := range []string{"desktop apps", "desktop see x", "desktop watch x", "desktop act click", "desktop request x", "desktop setup",
		"desktop lend c", "desktop replay run x", "desktop vm up", "desktop vm watch", "desktop vm take", "desktop vm act click", "mcp"} {
		if got := invocationClass(root, strings.Fields(args)); got == classOpen {
			t.Errorf("%q is open to a locked account", args)
		}
	}
}
