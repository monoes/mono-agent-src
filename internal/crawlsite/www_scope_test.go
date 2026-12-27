package crawlsite

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/capture"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type stubSink struct{}

func (stubSink) Write(env *capture.Envelope) (*capture.Result, error) {
	return &capture.Result{Path: "/tmp/stub", Bytes: 100}, nil
}

func TestSeedWWWRedirectStaysInScope(t *testing.T) {
	cases := []struct {
		name     string
		seed     string
		redirect string
	}{
		{"bare to www", "https://example.org/", "https://www.example.org/"},
		{"www to bare", "https://www.example.org/", "https://example.org/"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := &http.Client{
				Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					if req.URL.String() == tc.seed {
						h := make(http.Header)
						h.Set("Location", tc.redirect)
						return &http.Response{
							StatusCode: http.StatusMovedPermanently,
							Header:     h,
							Body:       io.NopCloser(strings.NewReader("")),
							Request:    req,
						}, nil
					}
					h := make(http.Header)
					h.Set("Content-Type", "text/html")
					body := `<html><head><title>Landed</title></head><body><p>A paragraph long enough, with commas, to read as prose.</p></body></html>`
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     h,
						Body:       io.NopCloser(strings.NewReader(body)),
						Request:    req,
					}, nil
				}),
			}
			c, err := New(Options{
				Seeds:             []string{tc.seed},
				Sink:              stubSink{},
				AllowPrivateHosts: true,
				RespectRobots:     false,
				Client:            client,
			})
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			sum, err := c.Run(context.Background())
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if len(sum.Pages) != 1 || sum.Pages[0].Title != "Landed" {
				t.Fatalf("expected 1 captured page 'Landed', got pages=%+v failed=%+v", sum.Pages, sum.Failed)
			}
		})
	}
}
