package comm

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWhatsAppPost_NonJSON502SurfacesHTTPStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte("<html><body>502 Bad Gateway</body></html>"))
	}))
	defer srv.Close()

	_, err := whatsappPost(context.Background(), srv.URL, "token", map[string]interface{}{"messaging_product": "whatsapp"})
	if err == nil {
		t.Fatal("expected error for 502 response")
	}
	if !strings.Contains(err.Error(), "HTTP 502") {
		t.Fatalf("expected HTTP 502 status in error, got: %v", err)
	}
}

func TestCommErrorBodyEcho_CapsLargeBodies(t *testing.T) {
	big := make([]byte, maxCommErrorBodyEcho+500)
	for i := range big {
		big[i] = 'a'
	}
	echo := commErrorBodyEcho(big)
	if !strings.Contains(echo, "500 bytes truncated") {
		t.Fatalf("expected truncation marker, got len=%d", len(echo))
	}
}
