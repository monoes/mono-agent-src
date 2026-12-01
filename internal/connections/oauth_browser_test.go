package connections

import (
	"context"
	"io"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
)

// An OAuth flow writes nothing to stdout, which carries the command's JSON
// result; it opens the page with this system's opener and reports the URL as
// a progress event.
func TestRunOAuthFlow_ReportsTheURLAndKeepsStdoutClean(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake opener is a shell script")
	}
	opened := fakeOpen(t)
	setBrowserRefusal(t, "")
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = w
	var urls []string
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	cfg := OAuthConfig{AuthURL: "https://provider.invalid/authorize", TokenURL: "https://provider.invalid/token", ClientID: "id", CallbackPort: freePort(t)}
	_, _ = RunOAuthFlow(ctx, cfg, time.Second, func(msg, kind string) {
		if kind == "url" {
			urls = append(urls, msg)
		}
	})
	os.Stdout = stdout
	w.Close()
	printed, _ := io.ReadAll(r)
	if len(printed) != 0 {
		t.Errorf("stdout = %q, want nothing", printed)
	}
	if len(urls) != 1 || !strings.HasPrefix(urls[0], "https://provider.invalid/authorize?") {
		t.Fatalf("url events = %q", urls)
	}
	if got := opened(); got != urls[0] {
		t.Errorf("opened %q, want %q", got, urls[0])
	}
}
