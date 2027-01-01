package openaiapi

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/monomind"
)

func realPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// webpVP8L is the header of a lossless WebP of w by h pixels.
func webpVP8L(w, h int) []byte {
	b := append([]byte("RIFF\x00\x00\x00\x00WEBPVP8L\x00\x00\x00\x00\x2f"), 0, 0, 0, 0)
	binary.LittleEndian.PutUint32(b[21:], uint32(w-1)|uint32(h-1)<<14)
	return b
}

// A picture must not change anything about what a claude turn may do: the options
// are those of a text turn, plus the attached files and the note in the prompt.
func TestClaudePictureDoesNotWidenTheTurn(t *testing.T) {
	var seen seenTurn
	h, secret := imgHarness(t, &seen, nil)
	text := `{"model":"claude/default","messages":[{"role":"user","content":"What colour?"}]}`
	if rec := post(h, anyPolicy, secret, text); rec.Code != http.StatusOK {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body)
	}
	assertScratchEmpty(t, h)
	plain := seen.opts
	if rec := post(h, anyPolicy, secret, imgBody("claude/default", dataURL("image/png", realPNG(t, 2, 2)))); rec.Code != http.StatusOK {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body)
	}
	pictured := seen.opts
	if len(pictured.Attach) != 1 || len(plain.Attach) != 0 {
		t.Fatalf("attach: %v and %v", pictured.Attach, plain.Attach)
	}
	for _, o := range []*monomind.ExecOptions{&plain, &pictured} {
		// The working and temp folders are the slot's, whichever slot is free.
		o.Prompt, o.Attach, o.Cwd, o.TempDir = "", nil, "", ""
		for _, k := range []string{"TMPDIR", "TMP", "TEMP"} {
			delete(o.Env, k)
		}
	}
	if !reflect.DeepEqual(plain, pictured) {
		t.Errorf("a picture changed the turn's options:\n%+v\n%+v", plain, pictured)
	}
	if pictured.Access != "" || len(pictured.Tools) != 0 || len(pictured.Settings) != 0 || len(pictured.AllowBashPrefixes) != 0 {
		t.Errorf("the turn must stay scoped with no tools: %+v", pictured)
	}
}

func TestClaudeAcceptsEveryPictureFormat(t *testing.T) {
	var j, g bytes.Buffer
	img := image.NewGray(image.Rect(0, 0, 3, 3))
	if err := jpeg.Encode(&j, img, nil); err != nil {
		t.Fatal(err)
	}
	if err := gif.Encode(&g, img, nil); err != nil {
		t.Fatal(err)
	}
	for mt, data := range map[string][]byte{"image/jpeg": j.Bytes(), "image/gif": g.Bytes(), "image/webp": webpVP8L(8000, 8000)} {
		t.Run(mt, func(t *testing.T) {
			var seen seenTurn
			h, secret := imgHarness(t, &seen, nil)
			rec := post(h, anyPolicy, secret, imgBody("claude/default", dataURL(mt, data)))
			if rec.Code != http.StatusOK || len(seen.opts.Attach) != 1 {
				t.Fatalf("status %d, body %s", rec.Code, rec.Body)
			}
			assertScratchEmpty(t, h)
		})
	}
}

// monomind gives claude a picture it cannot send as a path in the text, which a
// turn with no file tools cannot open: such a picture is refused instead.
func TestClaudeRefusesAPictureItCouldNotSee(t *testing.T) {
	huge := append(realPNG(t, 2, 2), make([]byte, claudeImageMaxBytes)...)
	tests := []struct {
		name, mt, contains string
		data               []byte
		status             int
	}{
		{"too wide", "image/png", "8000 pixels", realPNG(t, 8001, 1), 400},
		{"too tall", "image/webp", "8000 pixels", webpVP8L(1, 8001), 400},
		{"size not in the header", "image/png", "8000 pixels", tinyPNG, 400},
		{"over claude's byte limit", "image/png", "at most 5242880 bytes", huge, 413},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var seen seenTurn
			h, secret := imgHarness(t, &seen, nil, func(_ *Deps, c *Config) { c.MaxInputImageBytes, c.BodyLimit = 8<<20, 16<<20 })
			rec := post(h, anyPolicy, secret, imgBody("claude/default", dataURL(tc.mt, tc.data)))
			if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.contains) {
				t.Fatalf("status %d, body %s", rec.Code, rec.Body)
			}
			if seen.opts.Cwd != "" {
				t.Errorf("a refused picture must not start a turn")
			}
			assertScratchEmpty(t, h)
		})
	}
}

// readOnlyAgy is a monomind that runs antigravity read-only, which denies every tool.
func readOnlyAgy(t *testing.T) func(*Deps, *Config) {
	return func(d *Deps, _ *Config) {
		scan := loadScanFixture(t)
		for i := range scan.Agents {
			if scan.Agents[i].ID == "antigravity" {
				scan.Agents[i].SandboxModes = []string{monomind.SandboxReadOnly, monomind.SandboxFull}
				scan.Agents[i].SandboxModeReports = nil
			}
		}
		d.Catalog.Scan = func(context.Context) (*monomind.ScanResult, error) { return scan, nil }
	}
}

// monomind hands antigravity a picture as a file path; confined, it has no tool to open it.
func TestConfinedAntigravityRefusesPictures(t *testing.T) {
	var seen seenTurn
	h, secret := imgHarness(t, &seen, nil, readOnlyAgy(t))
	m, err := h.g.catalog.Resolve(context.Background(), "antigravity/gemini-3.8-flash-high")
	if err != nil || m.SandboxMode != monomind.SandboxReadOnly {
		t.Fatalf("the fixture is not confined: %+v %v", m, err)
	}
	if slices.Contains(h.g.cfg.Capabilities(m), "image_input") {
		t.Errorf("capabilities: %v", h.g.cfg.Capabilities(m))
	}
	rec := post(h, anyPolicy, secret, imgBody(m.ID, dataURL("image/png", realPNG(t, 2, 2))))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "no file tools") {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body)
	}
	if seen.opts.Cwd != "" {
		t.Errorf("a refused picture must not start a turn")
	}
}

// No runtime passes an OpenRouter model a picture yet: such a model refuses it.
func TestOpenRouterModelsStillRefusePictures(t *testing.T) {
	var seen seenTurn
	h, secret := imgHarness(t, &seen, nil, func(d *Deps, _ *Config) {
		d.Catalog.Models = func(_ context.Context, runtime, _ string) ([]monomind.RuntimeModel, error) {
			if runtime == "hermes" {
				return []monomind.RuntimeModel{{ID: "openrouter/some/model", Label: "m"}}, nil
			}
			return nil, nil
		}
	})
	rec := post(h, anyPolicy, secret, imgBody("hermes/openrouter/some/model", dataURL("image/png", realPNG(t, 2, 2))))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "text only") || seen.opts.Cwd != "" {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body)
	}
}
