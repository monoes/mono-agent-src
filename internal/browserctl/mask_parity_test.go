package browserctl

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The capture's content script (capture_mask.js) judges a secret with the same
// patterns as the read verbs.
func TestTheCaptureMasksWhatTheReadsMask(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "chrome-extension", "capture_mask.js"))
	if err != nil {
		t.Fatal(err)
	}
	for from, patterns := range map[string][]*regexp.Regexp{
		formLibJS: {regexp.MustCompile(`/\(\^\|\\s\)\(cc-[^\n]*?/(?:i)?\.test`), regexp.MustCompile(`/card\|[^\n]*?/(?:i)?\.test`)},
		maskJS:    {regexp.MustCompile(`/passw\|passcode[^\n]*?/i`), regexp.MustCompile(`/\\d\(\?:\[ -\]\?\\d\)\{12,18\}/g`)},
	} {
		for _, p := range patterns {
			found := strings.TrimSuffix(p.FindString(from), ".test")
			if found == "" || !strings.Contains(string(src), found) {
				t.Errorf("capture_mask.js lacks the reads' pattern %s %q", p, found)
			}
		}
	}
}
