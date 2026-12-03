package browserctl

import (
	"fmt"
	"html"

	"github.com/monoes/mono-agent/internal/extension"
)

// What of a page an agent's `capture page` and `crawl <url>` carry: the
// secrets the read verbs keep (read.go) stay out of these too. A person's own
// capture is as it was.

// MaskedCaptureExtension is the first extension whose capture can leave the
// secrets out.
const MaskedCaptureExtension = "1.15.0"

// ErrCaptureNeedsUpdate is an agent's capture asked of an extension that
// would hand back every secret on the page.
var ErrCaptureNeedsUpdate = fmt.Errorf("an agent's capture needs MonoAgent Bridge %s or newer, which keeps the page's secrets out of it: update the extension, or reload it from the browser's extensions page", MaskedCaptureExtension)

// maskCapture makes req one that leaves secrets out, or refuses.
func (s *Session) maskCapture(req *extension.CaptureRequest) error {
	if extension.OlderThan(s.info.Version, MaskedCaptureExtension) {
		return ErrCaptureNeedsUpdate
	}
	req.MaskSecrets = true
	return nil
}

// Bounds of a whole page's markup (MaskedHTML).
const (
	pageChars = 4_000_000
	pageNodes = 200_000
)

// MaskedHTML is the tab's page as an html read hands it out, whole: its title
// and body, secrets masked, hidden elements, code and unlisted attributes left
// out, addresses without what may be secret.
func (s *Session) MaskedHTML() (string, error) {
	res, err := s.Read(ReadRequest{Mode: ReadHTML, Selector: "body", Max: pageChars, Nodes: pageNodes, whole: true})
	if err != nil {
		return "", err
	}
	body := ""
	if len(res.Items) > 0 && res.Items[0] != nil {
		body = *res.Items[0]
	}
	if res.Truncated {
		body += "<!-- cut short: the page is longer than what is read -->"
	}
	return "<!doctype html><html><head><meta charset=\"utf-8\"><title>" + html.EscapeString(res.Title) + "</title></head>" + body + "</html>", nil
}
