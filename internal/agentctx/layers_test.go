package agentctx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLayerOrderAndScoping(t *testing.T) {
	g, p, r := t.TempDir(), t.TempDir(), t.TempDir()
	if err := Write(g, "GLOBAL"); err != nil {
		t.Fatal(err)
	}
	if err := Write(p, "PROFILE"); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(r, "AGENTS.md"), []byte("REPO"), 0o600)
	b, err := Resolve(Options{Kind: KindCoder, GlobalDir: g, ProfileDir: p, RepoDir: r})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, l := range b.Layers {
		names = append(names, l.Name)
	}
	want := []string{"App map", "Global instructions", "Profile instructions", "Chat kind: coder", "Repository AGENTS.md"}
	if strings.Join(names, "|") != strings.Join(want, "|") {
		t.Fatalf("layers %v, want %v", names, want)
	}
	// Another profile's folder is not read; non-coder kinds ignore the repo.
	b2, _ := Resolve(Options{Kind: KindDefault, GlobalDir: g, ProfileDir: t.TempDir(), RepoDir: r})
	if strings.Contains(b2.Prompt(), "PROFILE") || strings.Contains(b2.Prompt(), "REPO") {
		t.Fatalf("leaked a layer:\n%s", b2.Prompt())
	}
	if !strings.Contains(b2.Prompt(), "GLOBAL") {
		t.Fatal("global layer missing")
	}
	if _, err := os.Stat(filepath.Join(r, "AGENTS.md")); err != nil {
		t.Fatal("repo file must stay")
	}
}

func TestSizeCaps(t *testing.T) {
	g := t.TempDir()
	os.WriteFile(filepath.Join(g, InstructionsFile), []byte(strings.Repeat("é", MaxLayerBytes)), 0o600)
	b, err := Resolve(Options{GlobalDir: g, State: strings.Repeat("s", MaxLayerBytes*2)})
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, l := range b.Layers {
		if l.Bytes > MaxLayerBytes {
			t.Errorf("%s: %d bytes over the layer cap", l.Name, l.Bytes)
		}
		total += l.Bytes
	}
	if total > MaxBundleBytes {
		t.Errorf("bundle %d bytes, cap %d", total, MaxBundleBytes)
	}
	if err := Write(t.TempDir(), strings.Repeat("x", MaxLayerBytes+1)); err == nil {
		t.Error("oversize write accepted")
	}
}

func TestLinkedFileIsNotRead(t *testing.T) {
	g, other := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(other, "x"), []byte("SECRETFILE"), 0o600)
	if err := os.Symlink(filepath.Join(other, "x"), filepath.Join(g, InstructionsFile)); err != nil {
		t.Skip("no symlinks")
	}
	b, _ := Resolve(Options{GlobalDir: g})
	if strings.Contains(b.Prompt(), "SECRETFILE") {
		t.Fatal("followed a link")
	}
	if err := Write(g, "x"); err == nil {
		t.Fatal("wrote through a link")
	}
}

func TestEveryDomainHasARow(t *testing.T) {
	m := AppMap(KindDefault)
	for _, name := range []string{"People", "Communication", "Applications", "Publications", "Tasks", "Documents", "Media vault", "Vault (secrets)", "Profile info", "Workflows / Orgs"} {
		if !strings.Contains(m, "- "+name+":") {
			t.Errorf("App map lacks %s", name)
		}
	}
	for _, d := range Domains {
		if d.Belongs == "" || d.Command == "" || d.Draft == "" || d.Never == "" {
			t.Errorf("%s: incomplete row", d.Name)
		}
	}
}

func TestBadKindAndEmptyWriteRemoves(t *testing.T) {
	if _, err := Resolve(Options{Kind: "x"}); err == nil {
		t.Fatal("bad kind accepted")
	}
	d := t.TempDir()
	Write(d, "a")
	Write(d, "")
	if Read(d) != "" {
		t.Fatal("not removed")
	}
}
