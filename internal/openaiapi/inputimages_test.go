package openaiapi

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/monomind"
)

var tinyPNG = append([]byte("\x89PNG\r\n\x1a\n"), []byte("not really pixels")...)

func dataURL(mt string, b []byte) string {
	return "data:" + mt + ";base64," + base64.StdEncoding.EncodeToString(b)
}

func imgBody(model, url string) string {
	return fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":[{"type":"text","text":"What colour?"},{"type":"image_url","image_url":{"url":%q}}]}]}`, model, url)
}

// imgHarness has a monomind that takes attachments, and records what the turn saw.
type seenTurn struct {
	opts  monomind.ExecOptions
	files map[string][]byte
	modes map[string]os.FileMode
}

func imgHarness(t *testing.T, seen *seenTurn, fail error, mutate ...func(*Deps, *Config)) (*harness, string) {
	t.Helper()
	h := newHarness(t, func(ctx context.Context, o monomind.ExecOptions, onEvent func(monomind.Event)) (*monomind.TurnResult, error) {
		if seen != nil {
			seen.opts = o
			seen.files, seen.modes = map[string][]byte{}, map[string]os.FileMode{}
			for _, p := range o.Attach {
				b, err := os.ReadFile(p)
				if err != nil {
					t.Errorf("attached file unreadable: %v", err)
				}
				seen.files[p] = b
				if fi, err := os.Stat(p); err == nil {
					seen.modes[p] = fi.Mode().Perm()
				}
			}
		}
		if fail != nil {
			return nil, fail
		}
		return okTurn("blue")(ctx, o, onEvent)
	}, append([]func(*Deps, *Config){func(d *Deps, _ *Config) {
		d.Catalog.Caps = func(context.Context) (*monomind.CapabilitySet, error) {
			return monomind.NewCapabilitySet("2.22.0", monomind.CapAgentExecSandbox, monomind.CapAgentExecAttachments), nil
		}
	}}, mutate...)...)
	return h, h.key(t, "default", "app", false)
}

func assertScratchEmpty(t *testing.T, h *harness) {
	t.Helper()
	// A turn answered on its done event ends a moment later, and cleans up then.
	for i := 0; i < 500 && leftovers(h) > 0; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	filepath.WalkDir(h.scratch, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && d.Name() != ".lock" {
			t.Errorf("a file was left behind: %s", p)
		}
		return nil
	})
}

func leftovers(h *harness) (n int) {
	filepath.WalkDir(h.scratch, func(_ string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && d.Name() != ".lock" {
			n++
		}
		return nil
	})
	return n
}

func TestInlineImageReachesTheModelAndIsRemoved(t *testing.T) {
	for _, model := range []string{"codex/gpt-6-astra", "antigravity/gemini-3.8-flash-high", "claude/default"} {
		t.Run(model, func(t *testing.T) {
			var seen seenTurn
			pic := realPNG(t, 2, 2)
			h, secret := imgHarness(t, &seen, nil)
			rec := post(h, anyPolicy, secret, imgBody(model, dataURL("image/png", pic)))
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d, body %s", rec.Code, rec.Body)
			}
			if len(seen.opts.Attach) != 1 || !strings.HasSuffix(seen.opts.Attach[0], "image-1.png") {
				t.Fatalf("attach: %v", seen.opts.Attach)
			}
			p := seen.opts.Attach[0]
			if string(seen.files[p]) != string(pic) || seen.modes[p] != 0o600 {
				t.Errorf("file during the turn: %d bytes, mode %v", len(seen.files[p]), seen.modes[p])
			}
			if !strings.HasPrefix(p, h.scratch) || !strings.HasPrefix(seen.opts.Cwd, h.scratch) || !strings.HasPrefix(p, seen.opts.Cwd) {
				t.Errorf("the file must be inside the turn's working folder: %s (cwd %s)", p, seen.opts.Cwd)
			}
			if !strings.HasPrefix(seen.opts.Prompt, "What colour?") || !strings.Contains(seen.opts.Prompt, "1 image attached") {
				t.Errorf("prompt: %q", seen.opts.Prompt)
			}
			if strings.Contains(seen.opts.Prompt, "base64") {
				t.Errorf("the data must not travel in the prompt")
			}
			assertScratchEmpty(t, h)
			if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the file must be gone after the turn: %v", err)
			}
			for _, l := range h.logged() {
				if strings.Contains(l, base64.StdEncoding.EncodeToString(pic)) {
					t.Errorf("image data was logged: %s", l)
				}
			}
		})
	}
}

func TestInlineImageIsRemovedWhenTheTurnFails(t *testing.T) {
	var seen seenTurn
	h, secret := imgHarness(t, &seen, errors.New("boom"))
	rec := post(h, anyPolicy, secret, imgBody("codex/gpt-6-astra", dataURL("image/png", tinyPNG)))
	if rec.Code < 500 {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body)
	}
	if len(seen.opts.Attach) != 1 {
		t.Fatalf("attach: %v", seen.opts.Attach)
	}
	assertScratchEmpty(t, h)
}

func TestImagePartBase64AndImageOnlyMessage(t *testing.T) {
	var seen seenTurn
	h, secret := imgHarness(t, &seen, nil)
	body := fmt.Sprintf(`{"model":"codex/gpt-6-astra","messages":[{"role":"user","content":[{"type":"image","data":%q,"media_type":"image/png"}]}]}`,
		base64.StdEncoding.EncodeToString(tinyPNG))
	if rec := post(h, anyPolicy, secret, body); rec.Code != http.StatusOK {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body)
	}
	if len(seen.opts.Attach) != 1 {
		t.Errorf("attach: %v", seen.opts.Attach)
	}
}

func TestTextOnlyModelKeepsTheTextOnlyRefusal(t *testing.T) {
	h, secret := imgHarness(t, nil, nil)
	rec := post(h, anyPolicy, secret, imgBody("hermes/default", dataURL("image/png", tinyPNG)))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "are not supported: text only") {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body)
	}
}

func TestInlineImageRejections(t *testing.T) {
	big := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 2000)...)
	tests := []struct {
		name, url string
		status    int
		contains  string
	}{
		{"remote url is not downloaded", "https://example.com/a.png", 400, "only data: URLs"},
		{"http url", "http://127.0.0.1:9/a.png", 400, "only data: URLs"},
		{"file url", "file:///etc/passwd", 400, "only data: URLs"},
		{"not base64 encoded", "data:image/png,abc", 400, "base64"},
		{"no comma", "data:image/png;base64", 400, "comma"},
		{"bad base64", "data:image/png;base64,@@@@", 400, "not valid base64"},
		{"media type not an image", dataURL("text/html", tinyPNG), 400, "image/png"},
		{"svg", dataURL("image/svg+xml", []byte("<svg/>")), 400, "image/png"},
		{"bytes are not an image", dataURL("image/png", []byte("<html>hi</html>")), 400, "matches its media type"},
		{"media type disagrees with the bytes", dataURL("image/jpeg", tinyPNG), 400, "matches its media type"},
		{"empty", "data:image/png;base64,", 400, "matches its media type"},
		{"too big", dataURL("image/png", big), 413, "at most 1000 bytes"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var seen seenTurn
			h, secret := imgHarness(t, &seen, nil, func(_ *Deps, c *Config) { c.MaxInputImageBytes = 1000 })
			rec := post(h, anyPolicy, secret, imgBody("antigravity/gemini-3.8-flash-high", tc.url))
			if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.contains) {
				t.Fatalf("status %d, body %s", rec.Code, rec.Body)
			}
			if seen.opts.Cwd != "" {
				t.Errorf("a rejected image must not start a turn")
			}
			assertScratchEmpty(t, h)
		})
	}
}

func TestInlineImageCount(t *testing.T) {
	var seen seenTurn
	h, secret := imgHarness(t, &seen, nil, func(_ *Deps, c *Config) { c.MaxInputImages = 2 })
	part := fmt.Sprintf(`{"type":"image_url","image_url":{"url":%q}}`, dataURL("image/png", tinyPNG))
	body := func(n int) string {
		return `{"model":"codex/gpt-6-astra","messages":[{"role":"user","content":[` + strings.TrimSuffix(strings.Repeat(part+",", n), ",") + `]}]}`
	}
	if rec := post(h, anyPolicy, secret, body(2)); rec.Code != http.StatusOK || len(seen.opts.Attach) != 2 {
		t.Fatalf("two images: status %d, attach %v, body %s", rec.Code, seen.opts.Attach, rec.Body)
	}
	rec := post(h, anyPolicy, secret, body(3))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "at most 2 images") {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body)
	}
}

func TestInlineImageNeedsAttachmentsAndUserRoleAndNoAuto(t *testing.T) {
	// no attachments capability
	h := newHarness(t, okTurn("x"))
	secret := h.key(t, "default", "app", false)
	rec := post(h, anyPolicy, secret, imgBody("codex/gpt-6-astra", dataURL("image/png", tinyPNG)))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "agent-exec-attachments") {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body)
	}

	h, secret = imgHarness(t, nil, nil)
	asst := fmt.Sprintf(`{"model":"codex/gpt-6-astra","messages":[{"role":"user","content":"hi"},{"role":"assistant","content":[{"type":"image_url","image_url":{"url":%q}}]},{"role":"user","content":"and?"}]}`, dataURL("image/png", tinyPNG))
	if rec := post(h, anyPolicy, secret, asst); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "user messages only") {
		t.Fatalf("assistant image: status %d, body %s", rec.Code, rec.Body)
	}
}

func TestImageInputCanBeSwitchedOff(t *testing.T) {
	h, secret := imgHarness(t, nil, nil, func(_ *Deps, c *Config) { c.ImageInputRuntimes = []string{} })
	rec := post(h, anyPolicy, secret, imgBody("codex/gpt-6-astra", dataURL("image/png", tinyPNG)))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "text only") {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body)
	}
}

func TestInlineImagesUpToAdvertisedLimitsPassBodyCap(t *testing.T) {
	makePNG := func(size int) []byte {
		b := make([]byte, size)
		copy(b, tinyPNG)
		return b
	}
	multiImgBody := func(imgs ...[]byte) string {
		var parts []string
		for _, img := range imgs {
			parts = append(parts, fmt.Sprintf(`{"type":"image_url","image_url":{"url":%q}}`, dataURL("image/png", img)))
		}
		return `{"model":"codex/gpt-6-astra","messages":[{"role":"user","content":[` + strings.Join(parts, ",") + `]}]}`
	}

	var seen seenTurn
	h, secret := imgHarness(t, &seen, nil)

	// One image of exactly 1.5 MiB (~2 MiB base64) must succeed under default config.
	if rec := post(h, anyPolicy, secret, multiImgBody(makePNG(defaultMaxInputImageBytes))); rec.Code != http.StatusOK || len(seen.opts.Attach) != 1 {
		t.Fatalf("single 1.5 MiB image: status %d, attach %d, body %s", rec.Code, len(seen.opts.Attach), rec.Body)
	}
	// Two 800 KiB images must succeed.
	if rec := post(h, anyPolicy, secret, multiImgBody(makePNG(800<<10), makePNG(800<<10))); rec.Code != http.StatusOK || len(seen.opts.Attach) != 2 {
		t.Fatalf("two 800 KiB images: status %d, attach %d, body %s", rec.Code, len(seen.opts.Attach), rec.Body)
	}
	// Four 500 KiB images must succeed.
	if rec := post(h, anyPolicy, secret, multiImgBody(makePNG(500<<10), makePNG(500<<10), makePNG(500<<10), makePNG(500<<10))); rec.Code != http.StatusOK || len(seen.opts.Attach) != 4 {
		t.Fatalf("four 500 KiB images: status %d, attach %d, body %s", rec.Code, len(seen.opts.Attach), rec.Body)
	}
	// Text-only body over the 2 MiB BodyLimit must still be rejected with 413.
	bigText := `{"model":"codex/gpt-6-astra","messages":[{"role":"user","content":"` + strings.Repeat("a", defaultBodyLimit+100) + `"}]}`
	if rec := post(h, anyPolicy, secret, bigText); rec.Code != http.StatusRequestEntityTooLarge || decodeErrorBody(t, rec)["code"] != "request_too_large" {
		t.Fatalf("oversized text body: status %d, body %s", rec.Code, rec.Body)
	}
}
