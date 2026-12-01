package browserctl

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/monoes/mono-agent/internal/capture"
	"github.com/monoes/mono-agent/internal/extension"
)

// An agent's `capture page` follows the same site and tab rules as the other
// commands that read a page: the session's tab, on a page the caller may drive,
// in the browser those rules were checked on.

// CaptureMovedError is a capture of another page than the one checked: it is
// not kept.
type CaptureMovedError struct{ Checked, Captured string }

func (e *CaptureMovedError) Error() string {
	return fmt.Sprintf("the tab left %s while it was captured (the capture is of %s), so the capture was removed", e.Checked, e.Captured)
}

// Capture captures the session's tab. The extension refuses it when the tab is
// no longer on the checked origin, and a capture that turns out to be of
// another page is removed.
func (s *Session) Capture(req extension.CaptureRequest) (*capture.Result, error) {
	c, ok := s.sender.(extension.Capturer)
	if !ok {
		return nil, errors.New("this extension bridge cannot capture pages")
	}
	if s.tabID == 0 || s.blankTab {
		return nil, &BlankTabError{TabID: s.tabID, Profile: s.profile}
	}
	req.TabID, req.Target = s.tabID, s.target
	if s.policy.Agent {
		req.ExpectOrigin = BrowserOrigin(s.url)
		if err := s.maskCapture(&req); err != nil {
			return nil, err
		}
	}
	res, err := c.CapturePage(req)
	if err != nil || res == nil || !s.policy.Agent {
		return res, err
	}
	if Origin(res.Meta.URL) == Origin(s.url) && s.policy.Allowed(res.Meta.URL) {
		return res, nil
	}
	// Only a directory that is this capture's envelope is removed.
	if _, statErr := os.Stat(filepath.Join(res.Path, capture.MetaFile)); res.Path != "" && statErr == nil {
		if err := os.RemoveAll(res.Path); err != nil {
			return nil, fmt.Errorf("%w (removing %s failed: %v)", &CaptureMovedError{Origin(s.url), Origin(res.Meta.URL)}, res.Path, err)
		}
	}
	return nil, &CaptureMovedError{Origin(s.url), Origin(res.Meta.URL)}
}
