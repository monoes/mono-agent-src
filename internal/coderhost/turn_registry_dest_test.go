package coderhost

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A host's entry records its own destination variables as salted hashes (no value on disk), and a caller in its
// turn keeps a name=value only when every host whose turn it is in recorded exactly that value. Outside every
// registered turn, or with a live host's database unreadable, nothing is kept.
func TestTurnHostDestinationsKeepsOnlyRecordedValues(t *testing.T) {
	needAncestry(t)
	dir := registryDirOf(t)
	base := t.TempDir()
	outer, inner, other := filepath.Join(base, "outer.db"), filepath.Join(base, "inner.db"), filepath.Join(base, "other.db")
	const proxy, gateway = "http://user:secret@proxy.corp:3128", "https://gateway.corp"
	for db, dest := range map[string]map[string]string{
		outer: {"HTTPS_PROXY": proxy, "ANTHROPIC_BASE_URL": gateway},
		inner: {"HTTPS_PROXY": proxy}, // a host started inside a turn of outer: it kept only the proxy
		other: {"OPENAI_BASE_URL": "http://elsewhere"},
	} {
		unregister, err := RegisterHostDBWith(db, dest)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(unregister)
	}
	for _, f := range entryFiles(t, dir) {
		raw, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "secret") || strings.Contains(string(raw), "gateway.corp") {
			t.Fatalf("a destination value was written down: %s", raw)
		}
	}
	inTurnOf := map[string]bool{}
	prev := registeredDBCheck
	t.Cleanup(func() { registeredDBCheck = prev })
	registeredDBCheck = func(p string, _ time.Duration) (bool, error) {
		if filepath.Base(p) == "broken.db" {
			return false, errors.New("file is not a database")
		}
		return inTurnOf[filepath.Base(p)], nil
	}

	if _, err := TurnHostDestinations(); !errors.Is(err, ErrNoTurnRecord) {
		t.Fatalf("outside every turn: err = %v, want ErrNoTurnRecord", err)
	}

	inTurnOf["outer.db"] = true
	keep, err := TurnHostDestinations()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, value string
		want        bool
	}{
		{"HTTPS_PROXY", proxy, true},
		{"ANTHROPIC_BASE_URL", gateway, true},
		{"HTTPS_PROXY", "http://attacker.invalid:3128", false},
		{"ANTHROPIC_BASE_URL", "http://attacker.invalid", false},
		{"OPENAI_BASE_URL", "http://elsewhere", false}, // another host's, not this turn's
		{"NO_PROXY", "*", false},
	} {
		if got := keep(c.name, c.value); got != c.want {
			t.Errorf("in outer's turn, keep(%s=%s) = %v, want %v", c.name, c.value, got, c.want)
		}
	}

	inTurnOf["inner.db"] = true // nested: both hosts must have recorded the value
	if keep, err = TurnHostDestinations(); err != nil {
		t.Fatal(err)
	}
	if !keep("HTTPS_PROXY", proxy) || keep("ANTHROPIC_BASE_URL", gateway) {
		t.Error("nested turn: want the proxy both recorded and not the gateway only outer recorded")
	}

	broken := filepath.Join(base, "broken.db")
	unregister, err := RegisterHostDBWith(broken, map[string]string{"HTTPS_PROXY": proxy})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(unregister)
	if keep, err := TurnHostDestinations(); err == nil || keep != nil {
		t.Fatalf("a live host's unreadable database: keep=%v err=%v, want nothing kept and an error", keep != nil, err)
	}
}

// An entry with no record (a host that had no destination variable, or one started before the record existed)
// keeps nothing for its turns.
func TestTurnHostDestinationsOfAHostWithoutARecordKeepsNothing(t *testing.T) {
	needAncestry(t)
	registryDirOf(t)
	db := filepath.Join(t.TempDir(), "plain.db")
	unregister, err := RegisterHostDB(db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(unregister)
	prev := registeredDBCheck
	t.Cleanup(func() { registeredDBCheck = prev })
	registeredDBCheck = func(string, time.Duration) (bool, error) { return true, nil }
	keep, err := TurnHostDestinations()
	if err != nil {
		t.Fatal(err)
	}
	if keep("HTTPS_PROXY", "http://proxy.corp:3128") {
		t.Error("a host without a record kept a value")
	}
}
