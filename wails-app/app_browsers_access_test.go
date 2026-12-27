package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const accessInstance = "3f2a91c0-0000-4000-8000-000000000001"

// accessCLI fakes a CLI with one connected browser (version) and the given
// `browsers list` rows, and returns an app plus a reader of the argv log.
func accessCLI(t *testing.T, version, paired string) (*App, func() string) {
	t.Helper()
	dir := t.TempDir()
	argsLog := filepath.Join(dir, "args.log")
	script := `#!/bin/sh
echo "$*" >> '` + argsLog + `'
case "$*" in
  *" extension browsers list") echo '{"paired":` + paired + `,"pending":0}';;
  *" extension browsers allow bad"*) echo 'no such paired browser' >&2; exit 1;;
  *" extension browsers allow "*) echo '{"browser":{"id":"aaaa1111","label":"Edge","restricted":true,"allowed_profiles":["p-home"]}}';;
  *" extension browsers revoke bad"*) echo '{"error":"no such paired browser"}'; exit 1;;
  *" extension browsers revoke "*) echo '{"revoked":{"id":"aaaa1111"}}';;
  *" extension browsers") echo '{"running":true,"browsers":[{"instance":"` + accessInstance + `","label":"Edge","version":"` + version + `"}]}';;
  *" extension assign "*) echo '{"profile_id":"p-home","changed":[]}';;
  *"profile list"*) echo '[{"id":"p-work","name":"Work"},{"id":"p-home","name":"Personal"}]';;
  *) echo 'unexpected' >&2; exit 2;;
esac
`
	bin := filepath.Join(dir, fakeCLIName)
	if err := writeFakeCLI(bin, script); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MONOAGENTCLI_BIN", bin)
	a := newTestApp(t)
	a.ctx = context.Background()
	a.selectForTest("p-work")
	return a, func() string { b, _ := os.ReadFile(argsLog); return string(b) }
}

func pairedJSON(restricted, allowed string) string {
	return `[{"id":"aaaa1111","label":"Edge","instance":"` + accessInstance + `","restricted":` + restricted + `,"allowed_profiles":` + allowed + `}]`
}

func TestBrowserAssignGrantsAccessFirst(t *testing.T) {
	for _, tc := range []struct{ name, paired, wantAllow string }{
		{"nothing allowed yet", pairedJSON("true", `[]`), "allow aaaa1111 p-home\n"},
		{"keeps what is allowed", pairedJSON("true", `["p-work"]`), "allow aaaa1111 p-work p-home\n"},
		{"drops a deleted profile", pairedJSON("true", `["p-gone","p-work"]`), "allow aaaa1111 p-work p-home\n"},
		{"already allowed", pairedJSON("true", `["p-home"]`), ""},
		{"unrestricted", pairedJSON("false", `[]`), ""},
		{"no pairing record", `[]`, ""},
		{"another browser's pairing", strings.ReplaceAll(pairedJSON("true", `[]`), accessInstance, "other"), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, log := accessCLI(t, "1.12.0", tc.paired)
			if _, err := a.AssignBrowser("p-home", accessInstance); err != nil {
				t.Fatal(err)
			}
			got := log()
			allow, assign := strings.Index(got, "browsers allow"), strings.Index(got, "extension assign p-home "+accessInstance)
			if assign < 0 {
				t.Fatalf("never assigned:\n%s", got)
			}
			if tc.wantAllow == "" {
				if allow >= 0 {
					t.Fatalf("access was changed needlessly:\n%s", got)
				}
				return
			}
			if !strings.Contains(got, tc.wantAllow) || allow > assign {
				t.Fatalf("want %q before assign:\n%s", tc.wantAllow, got)
			}
		})
	}
}

func TestBrowserAssignToNoneGrantsNothing(t *testing.T) {
	a, log := accessCLI(t, "1.12.0", pairedJSON("true", `[]`))
	if _, err := a.AssignBrowser("p-home", ""); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(log(), "extension browsers") {
		t.Fatalf("unassigning looked at access:\n%s", log())
	}
}

func TestBrowserAssignReportsAFailedGrant(t *testing.T) {
	a, log := accessCLI(t, "1.12.0", strings.Replace(pairedJSON("true", `[]`), "aaaa1111", "bad1", 1))
	_, err := a.AssignBrowser("p-home", accessInstance)
	if err == nil || !strings.Contains(err.Error(), "no such paired browser") {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(log(), "extension assign") {
		t.Fatalf("assigned without access:\n%s", log())
	}
}

func TestBrowserAssignOldExtensionSaysReload(t *testing.T) {
	a, log := accessCLI(t, "1.4.9", pairedJSON("true", `[]`))
	_, err := a.AssignBrowser("p-home", accessInstance)
	if err == nil || !strings.Contains(err.Error(), "1.5.0") || !strings.Contains(err.Error(), "Reload") {
		t.Fatalf("err = %v", err)
	}
	if got := log(); strings.Contains(got, "allow") || strings.Contains(got, "assign") {
		t.Fatalf("an old extension still had something changed:\n%s", got)
	}
}

func TestBrowserAccessMetadata(t *testing.T) {
	a, _ := accessCLI(t, "1.12.0", pairedJSON("true", `["p-work"]`))
	r, err := a.GetBrowsers()
	if err != nil || len(r.Browsers) != 1 || len(r.Paired) != 1 || r.PairedError != "" {
		t.Fatalf("GetBrowsers = %+v, %v", r, err)
	}
	if b := r.Browsers[0]; b.PairedID != "aaaa1111" || !b.Restricted || b.Any || len(b.AllowedProfiles) != 1 || b.AllowedProfiles[0] != "p-work" {
		t.Fatalf("row = %+v", b)
	}

	a, _ = accessCLI(t, "1.12.0", pairedJSON("false", `[]`))
	if r, err = a.GetBrowsers(); err != nil || !r.Browsers[0].Any || r.Browsers[0].Restricted {
		t.Fatalf("unrestricted: %+v, %v", r, err)
	}

	a, _ = accessCLI(t, "1.12.0", `[]`)
	if r, err = a.GetBrowsers(); err != nil || r.Browsers[0].PairedID != "" || r.Browsers[0].Any || r.Browsers[0].AllowedProfiles == nil || r.Paired == nil {
		t.Fatalf("no record: %+v, %v", r, err)
	}

	a, _ = accessCLI(t, "1.12.0", `broken`)
	if r, err = a.GetBrowsers(); err != nil || len(r.Browsers) != 1 || r.PairedError == "" {
		t.Fatalf("an unreadable pairing list must not hide the browsers: %+v, %v", r, err)
	}
}

func TestBrowserAllowProfiles(t *testing.T) {
	a, log := accessCLI(t, "1.12.0", `[]`)
	p, err := a.AllowBrowserProfiles("aaaa1111", []string{"p-work", "p-home"}, false)
	if err != nil || p.ID != "aaaa1111" || !p.Restricted || p.Any {
		t.Fatalf("allow = %+v, %v", p, err)
	}
	if _, err := a.AllowBrowserProfiles("aaaa1111", nil, true); err != nil {
		t.Fatal(err)
	}
	if _, err := a.AllowBrowserProfiles("aaaa1111", nil, false); err != nil {
		t.Fatal(err)
	}
	got := log()
	for _, want := range []string{"allow aaaa1111 p-work p-home\n", "allow aaaa1111 --any\n", "allow aaaa1111\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("argv log missing %q:\n%s", want, got)
		}
	}
	if _, err := a.AllowBrowserProfiles("bad1", nil, true); err == nil {
		t.Error("a CLI failure was swallowed")
	}
}

func TestBrowserRevoke(t *testing.T) {
	a, log := accessCLI(t, "1.12.0", `[]`)
	if err := a.RevokeBrowser("aaaa1111"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(log(), "extension browsers revoke aaaa1111\n") {
		t.Fatalf("argv log:\n%s", log())
	}
	if err := a.RevokeBrowser("bad1"); err == nil || !strings.Contains(err.Error(), "no such paired browser") {
		t.Fatalf("err = %v", err)
	}
}

// Nothing that reads as a flag, or as no value, reaches the CLI.
func TestBrowserAccessRefusesBadArguments(t *testing.T) {
	a, log := accessCLI(t, "1.12.0", `[]`)
	for _, tc := range []struct {
		id       string
		profiles []string
		any      bool
	}{{"", nil, true}, {"--any", nil, false}, {"aaaa1111", []string{"--any"}, false}, {"aaaa1111", []string{" "}, false}, {"aaaa1111", []string{"p-work"}, true}} {
		if _, err := a.AllowBrowserProfiles(tc.id, tc.profiles, tc.any); err == nil {
			t.Errorf("accepted %+v", tc)
		}
	}
	for _, id := range []string{"", "--help"} {
		if err := a.RevokeBrowser(id); err == nil {
			t.Errorf("RevokeBrowser accepted %q", id)
		}
	}
	if log() != "" {
		t.Fatalf("the CLI was run:\n%s", log())
	}
}
