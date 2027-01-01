package main

import (
	"os"
	"testing"

	"github.com/monoes/mono-agent/internal/testhome"
)

// Tests never touch the real ~/.monoagent.
func TestMain(m *testing.M) {
	if fakeCLIShimMain() { // Windows: this binary is standing in for monoagentcli
		return
	}
	// An install of the desktop helper on this machine is never seen or asked.
	desktopHome = func() (string, error) { return os.UserHomeDir() }
	testhome.Main(m)
}
