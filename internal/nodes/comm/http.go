package comm

import (
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/monoes/mono-agent/internal/credhttp"
)

// commHTTP sends the comm nodes' REST requests (Twilio, WhatsApp): each
// carries the account's token, so a redirect elsewhere gets none of it
// (credhttp), and a 60s timeout bounds stalled servers.
var commHTTP = credhttp.Client(&http.Client{Timeout: 60 * time.Second})

const (
	maxCommResponseBody  = 64 << 20 // 64 MiB cap on any response body read
	maxCommErrorBodyEcho = 64 << 10 // 64 KiB cap on error body echoed into errors
)

func readCommBodyCapped(r io.Reader) ([]byte, error) {
	return io.ReadAll(io.LimitReader(r, maxCommResponseBody))
}

func commErrorBodyEcho(b []byte) string {
	if len(b) > maxCommErrorBodyEcho {
		return string(b[:maxCommErrorBodyEcho]) + fmt.Sprintf("…(%d bytes truncated)", len(b)-maxCommErrorBodyEcho)
	}
	return string(b)
}
