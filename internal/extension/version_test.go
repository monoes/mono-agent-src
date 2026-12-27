package extension

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestExtensionOutdated(t *testing.T) {
	for v, want := range map[string]bool{
		MinExtension: false, "1.12.1": false, "1.13.0": false, "2.0.0": false, "v1.12.0": false,
		"1.12.0-beta.1": false, "1.100.0": false, "1.12": false,
		"1.11.9": false, "1.9.3": false, "1.7.9": true, "1.7.1": true, "0.9": true, "": true, "  ": true, "garbage": true, "1.x": true,
	} {
		if got := ExtensionOutdated(v); got != want {
			t.Errorf("ExtensionOutdated(%q) = %v, want %v", v, got, want)
		}
	}
}

func TestExtensionUpdateNote(t *testing.T) {
	if got := ExtensionUpdateNote(MinExtension); got != "" {
		t.Errorf("a current extension got a note: %q", got)
	}
	for _, v := range []string{"1.7.1", ""} {
		n := ExtensionUpdateNote(v)
		if !strings.Contains(n, MinExtension) || !strings.Contains(n, "update") {
			t.Errorf("note for %q must name the minimum and how to update: %q", v, n)
		}
	}
}

// A command that fails on a browser with a stale extension says so.
func TestFailedCommandOnAStaleExtensionNamesTheUpdate(t *testing.T) {
	srv, _, _, _ := startStatusTestServer(t)
	_, id := mintRestricted(t, instA, "p-a")
	c, _ := fakeBrowser(t, srv, id, instA, "p-a")
	c.version = "1.7.1"
	registered := hookRegistered(t)

	errc := make(chan error, 1)
	go func() {
		_, err := srv.SendCommandTo(Target{Instance: instA, Profile: "p-a"}, &Command{ID: "stale-1", Type: CmdCreateTab}, time.Minute)
		errc <- err
	}()
	waitSignal(t, registered, "the waiter to register")
	srv.dispatch(c, &Response{ID: "stale-1", Success: false, Error: "unknown command: create_tab"})

	err := <-errc
	if err == nil || !strings.Contains(err.Error(), "unknown command") || !strings.Contains(err.Error(), "1.7.1") || !strings.Contains(err.Error(), MinExtension) {
		t.Fatalf("err = %v, want the extension error plus the update note", err)
	}
	if errors.Is(err, ErrBrowserGone) {
		t.Fatalf("not a disconnect: %v", err)
	}
}

// An extension between the floor and 1.12.0 serves every verb but `browser fill`
// (and profile sets), so it is not called outdated: nothing is said until a
// command it lacks fails, and then the note names the version that has it.
func TestAnExtensionBelowTheFullSetIsOnlyMentionedWhenAVerbIsMissing(t *testing.T) {
	if n := ExtensionUpdateNote("1.11.0"); n != "" {
		t.Errorf("1.11.0 is warned about up front: %q", n)
	}
	// the exact text chrome-extension/background.js throws for a verb it lacks
	base := errors.New("extension error: Unknown command type: form_run")
	err := withUpdateNote(base, "1.11.0")
	if !errors.Is(err, base) || !strings.Contains(err.Error(), FullExtension) || !strings.Contains(err.Error(), "update") {
		t.Errorf("a missing verb on 1.11.0: %v", err)
	}
	other := errors.New("extension error: no such tab")
	if got := withUpdateNote(other, "1.11.0"); got != other {
		t.Errorf("an unrelated failure got a note: %v", got)
	}
	if got := withUpdateNote(base, FullExtension); got != base {
		t.Errorf("a current extension got a note: %v", got)
	}
	// 1.12.0 supports profile sets, but lacks dialog/select_option (added in 1.13.0).
	if !SupportsProfileSets("1.12.0") {
		t.Error("1.12.0 must still support profile sets")
	}
	if SupportsProfileSets("1.11.9") {
		t.Error("1.11.9 must not support profile sets")
	}
	dialogErr := errors.New("extension error: Unknown command type: dialog")
	if got := withUpdateNote(dialogErr, "1.12.0"); !errors.Is(got, dialogErr) || !strings.Contains(got.Error(), FullExtension) {
		t.Errorf("1.12.0 missing dialog verb must get update note naming %s, got: %v", FullExtension, got)
	}
}

// TestBackgroundVerbsCoveredByFullExtension parses every command verb handled
// by chrome-extension/background.js and verifies each is listed in the
// verb-to-version table with a version <= FullExtension. Adding a new verb in
// background.js without bumping FullExtension (and recording its version here)
// will fail this test.
func TestBackgroundVerbsCoveredByFullExtension(t *testing.T) {
	verbVersion := map[string]string{
		"create_tab":         "1.8.0",
		"close_tab":          "1.8.0",
		"navigate":           "1.8.0",
		"reload":             "1.8.0",
		"page_info":          "1.8.0",
		"eval":               "1.8.0",
		"wait_load":          "1.8.0",
		"set_cookies":        "1.8.0",
		"get_cookies":        "1.8.0",
		"element":            "1.8.0",
		"elements":           "1.8.0",
		"has":                "1.8.0",
		"click":              "1.8.0",
		"input":              "1.8.0",
		"text":               "1.8.0",
		"attribute":          "1.8.0",
		"scroll":             "1.8.0",
		"keyboard_type":      "1.8.0",
		"keyboard_press":     "1.8.0",
		"wait_element":       "1.8.0",
		"race":               "1.8.0",
		"focus":              "1.8.0",
		"html":               "1.8.0",
		"property":           "1.8.0",
		"scroll_into_view":   "1.8.0",
		"insert_text":        "1.8.0",
		"select_option":      "1.13.0",
		"type_cdp":           "1.8.0",
		"eval_cdp":           "1.8.0",
		"cdp":                "1.8.0",
		"cdp_attach":         "1.8.0",
		"cdp_detach":         "1.8.0",
		"page_capture":       "1.8.0",
		"pick_element":       "1.8.0",
		"get_rect":           "1.8.0",
		"set_files":          "1.8.0",
		"query_count":        "1.8.0",
		"query_text":         "1.8.0",
		"fetch_image_base64": "1.8.0",
		"form_run":           "1.12.0",
		"set_binding":        "1.12.0",
		"list_tabs":          "1.8.0",
		"tab_group":          "1.8.0",
		"screenshot":         "1.8.0",
		"emulate":            "1.8.0",
		"watch_tab":          "1.8.0",
		"read_console":       "1.8.0",
		"read_network":       "1.8.0",
		"a11y_tree":          "1.8.0",
		"submit_guard":       "1.12.0",
		"submit_prompt":      "1.12.0",
		"dialog":             "1.13.0",
	}

	raw, err := os.ReadFile(filepath.Join("..", "..", "chrome-extension", "background.js"))
	if err != nil {
		t.Fatalf("read background.js: %v", err)
	}
	src := string(raw)
	unknownIdx := strings.Index(src, "Unknown command type:")
	if unknownIdx < 0 {
		t.Fatal("could not locate command switch in background.js")
	}
	switchIdx := strings.LastIndex(src[:unknownIdx], "switch (")
	if switchIdx < 0 {
		t.Fatal("could not locate switch start before Unknown command type")
	}
	re := regexp.MustCompile(`case\s+"([^"]+)"\s*:`)
	matches := re.FindAllStringSubmatch(src[switchIdx:unknownIdx], -1)
	if len(matches) == 0 {
		t.Fatal("no command cases found in background.js")
	}
	for _, m := range matches {
		verb := m[1]
		ver, ok := verbVersion[verb]
		if !ok {
			t.Errorf("verb %q in chrome-extension/background.js is missing from verbVersion table (add it and bump FullExtension if newer than %s)", verb, FullExtension)
			continue
		}
		if olderThan(FullExtension, ver) {
			t.Errorf("verb %q requires extension %s, which is newer than FullExtension=%s", verb, ver, FullExtension)
		}
	}
}
