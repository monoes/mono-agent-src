package mcp

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/zalando/go-keyring"

	"github.com/monoes/mono-agent/internal/resources"
	"github.com/monoes/mono-agent/internal/testhome"
)

// connection_resources never sends a connection's token to another service.
func TestConnectionResourcesRefusesAnotherPlatformsConnection(t *testing.T) {
	keyring.MockInit()
	testhome.SetHome(t, t.TempDir())
	s := newTestServerAllowMutations(t, true)
	github := seedMCPConnection(t, s, testProfile, "github", "ghp-secret-value")
	var mu sync.Mutex
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, r.URL.Path+" "+r.Header.Get("Authorization"))
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	prev := newResourcesClient
	newResourcesClient = func() *resources.Client {
		return &resources.Client{HTTP: srv.Client(), Endpoints: resources.Endpoints{Drive: srv.URL, Sheets: srv.URL, Gmail: srv.URL, Slack: srv.URL}}
	}
	t.Cleanup(func() { newResourcesClient = prev })
	for platform, kind := range map[string]string{"slack": "channels", "google_drive": "folders", "google_sheets": "spreadsheets", "gmail": "labels"} {
		text, err := callNamed(t, s, "connection_resources", map[string]interface{}{"id": github, "platform": platform, "type": kind})
		if err == nil || !strings.Contains(err.Error(), "goes only to its own service") || strings.Contains(text+err.Error(), "ghp-secret-value") {
			t.Errorf("%s: %v\n%s", platform, err, text)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 0 {
		t.Fatalf("requests were sent: %q", got)
	}
}

// node_run, an AI's own step, does not send one service's connection to another's node.
func TestNodeRunRefusesAnotherPlatformsConnection(t *testing.T) {
	keyring.MockInit()
	testhome.SetHome(t, t.TempDir())
	s := newTestServerAllowMutations(t, true)
	github := seedMCPConnection(t, s, testProfile, "github", "ghp-secret-value")
	for _, args := range []map[string]interface{}{
		{"type": "comm.slack", "config": map[string]interface{}{"credential_id": github, "operation": "list_channels"}},
		{"type": "comm.slack", "credential": github, "config": map[string]interface{}{"operation": "list_channels"}},
		{"type": "app.pipedrive", "credential": "github", "config": map[string]interface{}{}},
	} {
		text, err := callNamed(t, s, "node_run", args)
		if err == nil || !strings.Contains(err.Error(), "goes only to its own service") || strings.Contains(text+err.Error(), "ghp-secret-value") {
			t.Errorf("%v: %v\n%s", args, err, text)
		}
	}
}
