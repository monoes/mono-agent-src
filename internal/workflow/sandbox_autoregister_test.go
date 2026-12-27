package workflow

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/monoes/mono-agent/internal/fsconfine"
	"github.com/monoes/mono-agent/internal/testhome"
	"github.com/monoes/mono-agent/internal/vault"
)

// TestAutoRegisterItemImages_RespectsFSConfine verifies sandbox-2:
// autoRegisterItemImages must run fsconfine.Path(ctx, p) before stat/register
// so confined runs (org workdir or unapproved hidden-home guard) cannot pull
// outside images into the profile vault.
func TestAutoRegisterItemImages_RespectsFSConfine(t *testing.T) {
	home := t.TempDir()
	testhome.SetHome(t, home)
	profileRoot := filepath.Join(home, "profile")
	if err := os.MkdirAll(profileRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	outsideDir := filepath.Join(home, "Pictures")
	if err := os.MkdirAll(outsideDir, 0o755); err != nil {
		t.Fatal(err)
	}
	outsideImg := filepath.Join(outsideDir, "private.png")
	if err := os.WriteFile(outsideImg, []byte("png-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	insideImg := filepath.Join(profileRoot, "allowed.png")
	if err := os.WriteFile(insideImg, []byte("png-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}

	s := newExecStore(t)
	ctx := vault.ContextWithDB(context.Background(), s.RawDB())
	ctx = vault.ContextWithProfileID(ctx, "default")
	ctx = fsconfine.WithRoot(ctx, profileRoot)

	outputs := []NodeOutput{{
		Handle: "main",
		Items: []Item{
			NewItem(map[string]interface{}{"image_path": outsideImg}),
			NewItem(map[string]interface{}{"image_path": insideImg}),
		},
	}}

	autoRegisterItemImages(ctx, outputs, "wf-1", "exec-1")

	if vid, _ := outputs[0].Items[0].JSON["vault_id"].(string); vid != "" {
		t.Errorf("outside image was registered into vault with id %q; want skipped by fsconfine", vid)
	}
}
