package image

import (
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/monoes/mono-agent/internal/workflow"
)

func writeBatchTestPNG(t *testing.T, path string) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

func TestImageEditBatchFileNameTemplateAndSuffix(t *testing.T) {
	dir := t.TempDir()
	in1 := filepath.Join(dir, "a.png")
	in2 := filepath.Join(dir, "b.png")
	writeBatchTestPNG(t, in1)
	writeBatchTestPNG(t, in2)

	node := &ImageEditNode{}

	// Static file_name in a batch adds numeric suffix instead of overwriting.
	outDir1 := filepath.Join(dir, "out1")
	out, err := node.Execute(context.Background(), workflow.NodeInput{
		Items: []workflow.Item{
			workflow.NewItem(map[string]interface{}{"image_path": in1}),
			workflow.NewItem(map[string]interface{}{"image_path": in2}),
		},
	}, map[string]interface{}{
		"operation":  "resize",
		"width":      2,
		"height":     2,
		"output_dir": outDir1,
		"file_name":  "thumb.png",
	})
	if err != nil {
		t.Fatalf("static batch Execute: %v", err)
	}
	p0, _ := out[0].Items[0].JSON["image_path"].(string)
	p1, _ := out[0].Items[1].JSON["image_path"].(string)
	if filepath.Base(p0) != "thumb.png" || filepath.Base(p1) != "thumb_2.png" {
		t.Fatalf("got outputs %q and %q, want thumb.png and thumb_2.png", p0, p1)
	}
	for _, p := range []string{p0, p1} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("expected file %q on disk: %v", p, err)
		}
	}

	// Per-item template in file_name resolves per item.
	outDir2 := filepath.Join(dir, "out2")
	out, err = node.Execute(context.Background(), workflow.NodeInput{
		Items: []workflow.Item{
			workflow.NewItem(map[string]interface{}{"image_path": in1, "slug": "first"}),
			workflow.NewItem(map[string]interface{}{"image_path": in2, "slug": "second"}),
		},
	}, map[string]interface{}{
		"operation":  "resize",
		"width":      2,
		"height":     2,
		"output_dir": outDir2,
		"file_name":  "{{ $json.slug }}.png",
	})
	if err != nil {
		t.Fatalf("template batch Execute: %v", err)
	}
	p0, _ = out[0].Items[0].JSON["image_path"].(string)
	p1, _ = out[0].Items[1].JSON["image_path"].(string)
	if filepath.Base(p0) != "first.png" || filepath.Base(p1) != "second.png" {
		t.Fatalf("got outputs %q and %q, want first.png and second.png", p0, p1)
	}
}
