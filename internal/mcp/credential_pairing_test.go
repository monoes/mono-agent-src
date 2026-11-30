package mcp

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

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

// A cancellation does not cut off a call that changes something: node_run's
// step goes on to its end (and its record is written after it).
func TestCancelledNotificationDoesNotStopAMutatingCall(t *testing.T) {
	testhome.SetHome(t, t.TempDir())
	s := newTestServerAllowMutations(t, true)
	started, release := make(chan struct{}), make(chan struct{})
	aborted := make(chan bool, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		close(started)
		select {
		case <-r.Context().Done():
			aborted <- true
		case <-release:
			aborted <- false
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	served := make(chan error, 1)
	go func() { served <- s.Serve(context.Background(), inR, outW); outW.Close() }()
	go func() { _, _ = io.Copy(io.Discard, outR) }()
	send := func(line string) {
		if _, err := io.WriteString(inW, line+"\n"); err != nil {
			t.Fatal(err)
		}
	}
	send(callToolReq(5, "node_run", map[string]interface{}{"type": "http.request", "config": map[string]interface{}{"url": srv.URL, "method": "GET"}}))
	select {
	case <-started:
	case <-time.After(20 * time.Second):
		t.Fatal("the step never made its request")
	}
	send(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":5}}`)
	select {
	case <-aborted:
		t.Fatal("the cancellation cut the step off")
	case <-time.After(500 * time.Millisecond):
	}
	close(release)
	if <-aborted {
		t.Fatal("the step's request was aborted")
	}
	inW.Close()
	if err := <-served; err != nil {
		t.Fatal(err)
	}
}
