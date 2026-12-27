package opgate

import (
	"testing"
)

func TestNamedGatesRegistryAndDefaults(t *testing.T) {
	gates := Gates()
	if len(gates) == 0 {
		t.Fatal("Gates() returned empty registry")
	}
	seen := map[string]bool{}
	for _, g := range gates {
		if g.Name == "" || g.Description == "" {
			t.Fatalf("gate entry missing name or description: %+v", g)
		}
		if seen[g.Name] {
			t.Fatalf("duplicate gate name %q", g.Name)
		}
		seen[g.Name] = true
		if !Known(g.Name) {
			t.Fatalf("Known(%q) = false, want true", g.Name)
		}
		if IsDisabled(g.Name) {
			t.Fatalf("gate %q is disabled by default, want enabled", g.Name)
		}
	}
	for _, want := range []string{"doomsday", "coder", "vault", "browser", "orgsign", "people", "hil", "workflows"} {
		if !Known(want) {
			t.Fatalf("expected gate %q in registry", want)
		}
	}
	if Known("not-a-real-gate") {
		t.Fatal("Known(unknown) = true, want false")
	}
}

func TestRefusalForRespectsPerGateDisabledSetAndUnconditionalStaysGuarded(t *testing.T) {
	SetForTest(t, func(recovery bool) string {
		if recovery {
			return "recovery refusal"
		}
		return "plain refusal"
	})

	// Default: all gates ON.
	if got := RefusalFor("doomsday"); got != "plain refusal" {
		t.Fatalf("RefusalFor(doomsday) = %q, want plain refusal", got)
	}
	if got := RecoveryRefusalFor("daemon"); got != "recovery refusal" {
		t.Fatalf("RecoveryRefusalFor(daemon) = %q, want recovery refusal", got)
	}
	if why, busy := RecoveryCheckFor("vault"); why != "recovery refusal" || busy != nil {
		t.Fatalf("RecoveryCheckFor(vault) = (%q, %v), want (recovery refusal, nil)", why, busy)
	}

	// Disable only doomsday and daemon.
	SetDisabledForTest(t, "doomsday", "daemon", "vault")

	if got := RefusalFor("doomsday"); got != "" {
		t.Fatalf("RefusalFor(doomsday) when disabled = %q, want empty", got)
	}
	if got := RecoveryRefusalFor("daemon"); got != "" {
		t.Fatalf("RecoveryRefusalFor(daemon) when disabled = %q, want empty", got)
	}
	if why, busy := RecoveryCheckFor("vault"); why != "" || busy != nil {
		t.Fatalf("RecoveryCheckFor(vault) when disabled = (%q, %v), want (\"\", nil)", why, busy)
	}

	// Other gates remain ON.
	if got := RefusalFor("coder"); got != "plain refusal" {
		t.Fatalf("RefusalFor(coder) = %q, want plain refusal", got)
	}
	// Unconditional Refusal and RecoveryRefusal are NEVER disabled.
	if got := Refusal(); got != "plain refusal" {
		t.Fatalf("unconditional Refusal() = %q, want plain refusal", got)
	}
	if got := RecoveryRefusal(); got != "recovery refusal" {
		t.Fatalf("unconditional RecoveryRefusal() = %q, want recovery refusal", got)
	}
}

func TestUnknownGateFailsClosed(t *testing.T) {
	SetForTest(t, func(bool) string { return "plain refusal" })
	SetDisabledForTest(t, "nonexistent_gate")
	if IsDisabled("nonexistent_gate") {
		t.Fatal("IsDisabled(unknown) = true, want false (fail closed)")
	}
	if got := RefusalFor("nonexistent_gate"); got != "plain refusal" {
		t.Fatalf("RefusalFor(unknown) = %q, want plain refusal", got)
	}
}

func TestParseAndFormatDisabled(t *testing.T) {
	if got := ParseDisabled(""); len(got) != 0 {
		t.Fatalf("ParseDisabled(empty) = %v, want empty", got)
	}
	if got := ParseDisabled("not valid json"); len(got) != 0 {
		t.Fatalf("ParseDisabled(invalid) = %v, want empty (fail closed)", got)
	}
	got := ParseDisabled(`["workflows", "doomsday", "unknown_gate", "DOOMSDAY"]`)
	if !got["workflows"] || !got["doomsday"] || got["unknown_gate"] || len(got) != 2 {
		t.Fatalf("ParseDisabled returned %v, want {doomsday, workflows}", got)
	}
	formatted := FormatDisabled(got)
	if formatted != `["doomsday","workflows"]` {
		t.Fatalf("FormatDisabled = %q, want %q", formatted, `["doomsday","workflows"]`)
	}
	if empty := FormatDisabled(nil); empty != "[]" {
		t.Fatalf("FormatDisabled(nil) = %q, want []", empty)
	}
}
