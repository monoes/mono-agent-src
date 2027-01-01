package openaiapi

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/monomind"
)

// openRouterHarness lists an OpenRouter and another model for every runtime, on
// a monomind with the given capabilities beside the sandbox and attachments.
func openRouterHarness(t *testing.T, seen *seenTurn, extra ...string) (*harness, string) {
	t.Helper()
	return imgHarness(t, seen, nil, func(d *Deps, _ *Config) {
		d.Catalog.Models = func(context.Context, string, string) ([]monomind.RuntimeModel, error) {
			return []monomind.RuntimeModel{{ID: "openrouter/some/model", Label: "m"}, {ID: "other/model", Label: "o"}}, nil
		}
		d.Catalog.Scan = func(context.Context) (*monomind.ScanResult, error) {
			scan := loadScanFixture(t)
			for _, id := range []string{"pi", "pi-rpc", "opencode"} {
				e := scan.Agents[0]
				e.ID, e.NativeSandbox, e.SandboxModes, e.SandboxModeReports = id, "", nil, nil
				scan.Agents = append(scan.Agents, e)
			}
			return scan, nil
		}
		d.Catalog.Caps = func(context.Context) (*monomind.CapabilitySet, error) {
			return monomind.NewCapabilitySet("2.39.0", append(extra, monomind.CapAgentExecSandbox, monomind.CapAgentExecAttachments)...), nil
		}
	})
}

func TestOpenRouterModelsTakePictures(t *testing.T) {
	for _, runtime := range []string{"pi", "pi-rpc", "opencode"} {
		t.Run(runtime, func(t *testing.T) {
			var seen seenTurn
			h, secret := openRouterHarness(t, &seen, monomind.CapAgentExecAttachImages)
			data := realPNG(t, 2, 2)
			rec := post(h, anyPolicy, secret, imgBody(runtime+"/openrouter/some/model", dataURL("image/png", data)))
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d, body %s", rec.Code, rec.Body)
			}
			if len(seen.opts.Attach) != 1 || string(seen.files[seen.opts.Attach[0]]) != string(data) {
				t.Errorf("attached %v", seen.opts.Attach)
			}
			if seen.opts.Access != "" || len(seen.opts.Tools) != 0 {
				t.Errorf("a picture must not widen the turn: %+v", seen.opts)
			}
			assertScratchEmpty(t, h)
		})
	}
}

// An older monomind would list the file's path: no picture may go to it.
func TestOpenRouterPicturesNeedMonomindImageParts(t *testing.T) {
	var seen seenTurn
	h, secret := openRouterHarness(t, &seen)
	rec := post(h, anyPolicy, secret, imgBody("pi/openrouter/some/model", dataURL("image/png", realPNG(t, 2, 2))))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "monomind cannot show images") || seen.opts.Cwd != "" {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body)
	}
}

func TestOnlyOpenRouterModelsOfThoseRuntimesTakePictures(t *testing.T) {
	var seen seenTurn
	h, secret := openRouterHarness(t, &seen, monomind.CapAgentExecAttachImages)
	rec := post(h, anyPolicy, secret, imgBody("pi/other/model", dataURL("image/png", realPNG(t, 2, 2))))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "text only") || seen.opts.Cwd != "" {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body)
	}
}

// monomind refuses a picture for a model without image input: the caller is told so.
func TestModelWithoutImageInputIsA400(t *testing.T) {
	e := turnError(&monomind.TurnResult{ExitCode: 1, Err: &monomind.ProtocolError{
		Code: monomind.ErrUnsupported, Message: `model openrouter/v/blind cannot take image input (pi does not list "image" among its inputs)`,
	}}, nil)
	if e == nil || e.Status != http.StatusBadRequest || !strings.Contains(e.Message, "cannot take pictures") {
		t.Fatalf("%+v", e)
	}
}
