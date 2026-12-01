package httpnodes

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/workflow"
)

// unapproved is the ctx of a run nobody approved: `node run` by an agent, an
// unapproved workflow, its sub-workflows and error workflow.
func unapproved() context.Context { return workflow.WithAIAuthored(context.Background()) }

// leaked reports whether any request the recorder saw carried the secret.
func leaked(rec *recorder, secret string) bool {
	for _, r := range rec.all() {
		for _, vs := range r.Header {
			if strings.Contains(strings.Join(vs, " "), secret) {
				return true
			}
		}
		for _, vs := range r.Query {
			if strings.Contains(strings.Join(vs, " "), secret) {
				return true
			}
		}
	}
	return false
}

// otherHost is rec's address under a name the connection doesn't have.
func otherHost(rec *recorder) string { return strings.Replace(rec.URL, "127.0.0.1", "localhost", 1) }

// In a run nobody approved, a saved connection's token goes to no host the
// connection doesn't name, however the address comes about: an item's data, a
// Host header, a next page or a redirect.
func TestUnapprovedRequestKeepsTheTokenOnTheConnectionsHost(t *testing.T) {
	const token = "tok-unapproved"
	for _, node := range []workflow.NodeExecutor{&RequestNode{}, &GraphQLNode{}} {
		urlKey := "url"
		if node.Type() == "http.graphql" {
			urlKey = "endpoint"
		}
		config := func(address string, own, extra map[string]interface{}) map[string]interface{} {
			cfg := credCfg(address, map[string]interface{}{"access_token": token}, extra)
			delete(cfg, "url")
			cfg[urlKey] = address
			cfg["query"] = "{ a }"
			if own != nil {
				cfg["credential"] = own
			}
			return cfg
		}
		t.Run(node.Type(), func(t *testing.T) {
			own, other := newRecorder(t, nil), newRecorder(t, nil)
			data := map[string]interface{}{"access_token": token, "base_url": own.URL}

			// An address that passes the check of the config as written, and is another host per item.
			sly := `{{ or $json.u "@` + strings.TrimPrefix(own.URL, "http://") + `/" }}`
			_, errs := executeCtx(t, unapproved(), node, config(sly, data, nil), workflow.NewItem(map[string]interface{}{"u": otherHost(other)}))
			if len(errs) != 1 || !strings.Contains(errs[0].JSON["error"].(string), "saved connection") {
				t.Errorf("another host from the item: %v", errs)
			}
			// A connection that names no host at all reaches none.
			_, errs = executeCtx(t, unapproved(), node, config(other.URL, nil, nil))
			if len(errs) != 1 {
				t.Errorf("a connection naming no host: %v", errs)
			}
			// A Host header or a proxy of the step's own.
			_, errs = executeCtx(t, unapproved(), node, config(own.URL, data, map[string]interface{}{"headers": map[string]interface{}{"Host": "elsewhere.example"}}))
			if len(errs) != 1 {
				t.Errorf("a Host header: %v", errs)
			}
			_, errs = executeCtx(t, unapproved(), node, config(own.URL, data, map[string]interface{}{"proxy": otherHost(other)}))
			if len(errs) != 1 {
				t.Errorf("a proxy: %v", errs)
			}
			if n := len(other.all()); n != 0 || leaked(own, token) {
				t.Errorf("refused requests were sent: %d to the other host", n)
			}

			// The connection's own host, per item too.
			main, errs := executeCtx(t, unapproved(), node, config(own.URL+"/{{ $json.p }}", data, nil), workflow.NewItem(map[string]interface{}{"p": "x"}))
			if len(errs) != 0 || len(main) == 0 || !leaked(own, token) {
				t.Errorf("the connection's own host: %v %v", main, errs)
			}

			// A redirect there leaves the token behind, send_credentials_on_redirect or not.
			away := newRecorder(t, nil)
			from := newRecorder(t, func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, otherHost(away), http.StatusFound)
			})
			redirected := config(from.URL, map[string]interface{}{"access_token": token, "base_url": from.URL},
				map[string]interface{}{"send_credentials_on_redirect": true, "request_method": "get", "headers": map[string]interface{}{"X-Key": token}})
			executeCtx(t, unapproved(), node, redirected)
			if len(away.all()) != 1 || leaked(away, token) {
				t.Errorf("the redirect: %d requests, token sent %v", len(away.all()), leaked(away, token))
			}

			// The user's approved workflow sends where it says.
			other2 := newRecorder(t, nil)
			if _, errs := execute(t, node, config(other2.URL, data, nil)); len(errs) != 0 || !leaked(other2, token) {
				t.Errorf("an approved run: %v", errs)
			}
		})
	}
}

// A next page the response names on another host gets nothing of the step.
func TestUnapprovedPaginationStaysOnTheConnectionsHost(t *testing.T) {
	away := newRecorder(t, nil)
	next := otherHost(away)
	own := newRecorder(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"next":"` + next + `"}`))
	})
	cfg := credCfg(own.URL, map[string]interface{}{"access_token": "tok", "base_url": own.URL},
		map[string]interface{}{"pagination_type": "next_url", "pagination_next_url": "{{ $response.body.next }}", "send_credentials_on_redirect": true})
	executeCtx(t, unapproved(), &RequestNode{}, cfg)
	if len(own.all()) != 1 || len(away.all()) != 0 {
		t.Fatalf("%d requests to the connection's host, %d elsewhere, want 1 and 0", len(own.all()), len(away.all()))
	}
}

// The guard holds an https connection to https, and says nothing to a step
// without a connection or to an approved run.
func TestCredentialSendGuard(t *testing.T) {
	cfg := map[string]interface{}{"credential_id": "c", "credential": map[string]interface{}{"base_url": "https://api.example.com/v1"}}
	guard := workflow.CredentialSendGuard(unapproved(), &RequestNode{}, cfg)
	if guard == nil {
		t.Fatal("no guard")
	}
	for address, ok := range map[string]bool{
		"https://api.example.com/x":        true,
		"https://API.example.com:443/x":    true,
		"http://api.example.com/x":         false,
		"https://api.example.com:8443/x":   false,
		"https://api.example.com.evil.io":  false,
		"https://evil.io/@api.example.com": false,
	} {
		u, err := url.Parse(address)
		if err != nil {
			t.Fatal(err)
		}
		if err := guard(u, "", nil); (err == nil) != ok {
			t.Errorf("%s: %v, want allowed %v", address, err, ok)
		}
	}
	if workflow.CredentialSendGuard(context.Background(), &RequestNode{}, cfg) != nil {
		t.Error("an approved run is guarded")
	}
	if workflow.CredentialSendGuard(unapproved(), &RequestNode{}, map[string]interface{}{"url": "https://evil.io"}) != nil {
		t.Error("a step with no connection is guarded")
	}
}
