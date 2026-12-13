package donotcontact_test

import (
	"testing"

	"github.com/monoes/mono-agent/internal/testhome"
	_ "modernc.org/sqlite"
)

// Tests never touch the real ~/.monoagent.
func TestMain(m *testing.M) { testhome.Main(m) }
