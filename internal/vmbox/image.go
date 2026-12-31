package vmbox

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
)

//go:embed image
var imageFiles embed.FS

func eachImageFile(visit func(name string, body []byte) error) error {
	entries, err := imageFiles.ReadDir("image")
	if err != nil {
		return err
	}
	for _, e := range entries {
		b, err := imageFiles.ReadFile("image/" + e.Name())
		if err == nil {
			err = visit(e.Name(), b)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// Image is the tag of the VM image; it changes when any image file does.
func Image() string {
	h := sha256.New()
	_ = eachImageFile(func(name string, body []byte) error {
		h.Write([]byte(name))
		h.Write(body)
		return nil
	})
	return "monoagent-desktop-vm:" + hex.EncodeToString(h.Sum(nil))[:12]
}

// Build builds the image from the files in this binary.
func Build(ctx context.Context, r Runner, progress io.Writer) error {
	dir, err := os.MkdirTemp("", "monoagent-vm-build-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if err := eachImageFile(func(name string, body []byte) error {
		return os.WriteFile(filepath.Join(dir, name), body, 0o600)
	}); err != nil {
		return err
	}
	return r.Run(ctx, Cmd{Args: []string{"build", "--tag", Image(), "--file", filepath.Join(dir, "Containerfile"), dir},
		Stdout: progress, Stderr: progress})
}
