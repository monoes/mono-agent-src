package crawlsite

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/capture"
)

type auditMemSink struct{}

func (auditMemSink) Write(env *capture.Envelope) (*capture.Result, error) {
	return &capture.Result{Path: "/mem", Meta: env.Meta}, nil
}

func TestAuditIPv6NormalizeAndWildcardScope(t *testing.T) {
	got, err := normalizeURL("http://[2606:2800:220::1]:8080/docs#top")
	if err != nil {
		t.Fatalf("normalizeURL IPv6 with port: %v", err)
	}
	if got != "http://[2606:2800:220::1]:8080/docs" {
		t.Fatalf("got %q", got)
	}
	gotDefault, err := normalizeURL("http://[2606:2800:220::1]:80/")
	if err != nil {
		t.Fatalf("normalizeURL IPv6 default port: %v", err)
	}
	if gotDefault != "http://[2606:2800:220::1]/" {
		t.Fatalf("got %q", gotDefault)
	}

	sc := newScope(true)
	sc.add("*.")
	sc.add("[::1]:8080")
	if sc.allows("evil.com.") {
		t.Fatal("scope.add(\"*.\") must not allow arbitrary FQDN hosts")
	}
	if !sc.allows("::1") {
		t.Fatal("scope.add(\"[::1]:8080\") should allow ::1")
	}
}

func TestAuditFetchSniffsBinaryWithMissingContentType(t *testing.T) {
	pngMagic := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 13}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header()["Content-Type"] = nil // suppress Go's automatic Content-Type
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(pngMagic)
	}))
	defer srv.Close()

	c, err := New(Options{
		Seeds:             []string{srv.URL + "/download"},
		AllowPrivateHosts: true,
		Sink:              auditMemSink{},
	})
	if err != nil {
		t.Fatal(err)
	}
	sum, err := c.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(sum.Pages) != 0 {
		t.Fatalf("expected binary response to be skipped, got %d pages", len(sum.Pages))
	}
	if len(sum.Skipped) != 1 {
		t.Fatalf("expected 1 skipped note, got %+v", sum.Skipped)
	}
}

func TestAuditCharsetDecoding(t *testing.T) {
	// ISO-8859-1 encoded "Café" (0xE9)
	raw := []byte("<html><head><title>Caf\xe9</title></head><body><p>Hello Caf\xe9 world with enough prose to score.</p></body></html>")
	pageURL, _ := url.Parse("https://example.com/post")
	ex, err := extractPageWithContentType(raw, "text/html; charset=iso-8859-1", pageURL)
	if err != nil {
		t.Fatal(err)
	}
	if ex.Title != "Café" {
		t.Errorf("Title = %q, want Café", ex.Title)
	}
}

func TestAuditRobotsBOMAndSharedGroup(t *testing.T) {
	body := append([]byte{0xEF, 0xBB, 0xBF}, []byte(
		"User-agent: monoagent-crawl\nUser-agent: *\nDisallow: /secret\n\nUser-agent: *\nDisallow: /other\n",
	)...)
	rules := parseRobots(body, DefaultUserAgent)
	if rules.allowed("/secret") {
		t.Fatal("shared group naming monoagent-crawl + * must disallow /secret")
	}
	if !rules.allowed("/other") {
		t.Fatal("specific shared group must win over later * group")
	}
}

func TestAuditMarkdownBrParensAndFences(t *testing.T) {
	got := render(t, `<p>line1<br>line2</p><p><a href="https://example.com/Foo_(bar)">wiki</a></p><pre>`+"```go\nfmt.Println()\n```"+`</pre>`)
	if !strings.Contains(got, "line1  \nline2") {
		t.Errorf("<br> line break lost:\n%q", got)
	}
	if !strings.Contains(got, "[wiki](https://example.com/Foo_%28bar%29)") {
		t.Errorf("parentheses in URL not escaped:\n%q", got)
	}
	if !strings.Contains(got, "````\n```go") {
		t.Errorf("code block containing triple backticks did not use wider fence:\n%q", got)
	}
}
