package setup

import (
	"os"
	"strings"
	"testing"
)

func TestTheAdminCommandInstallsRootOwnedAndKeepsRules(t *testing.T) {
	c := adminCommand("/Apps/Mono Agent.app/Contents/Helpers/H.app", "/tmp/x/rules.json", false)
	for _, want := range []string{"/usr/bin/ditto '/Apps/Mono Agent.app/Contents/Helpers/H.app'", "/usr/sbin/chown -R root:wheel", "/bin/chmod -R go-w"} {
		if !strings.Contains(c, want) {
			t.Errorf("missing %q in %s", want, c)
		}
	}
	if strings.Contains(c, "sudo") || strings.Contains(c, "rules.json") {
		t.Errorf("%s", c)
	}
	if !strings.Contains(adminCommand("a", "/tmp/x/rules.json", true), "/tmp/x/rules.json") {
		t.Error("no rules")
	}
}

func TestEverythingIsWrittenOnlyWhenChosen(t *testing.T) {
	for _, everything := range []bool{false, true} {
		dir := t.TempDir()
		if _, err := PackagedInstall("app", dir, everything); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(dir + "/rules.json")
		if err != nil || strings.Contains(string(b), `"*"`) != everything {
			t.Fatalf("%v %s %v", everything, b, err)
		}
	}
}
