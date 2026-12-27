package comm

import (
	"net/http"
	"time"

	"github.com/monoes/mono-agent/internal/credhttp"
)

// commHTTP sends the comm nodes' REST requests (Twilio, WhatsApp): each
// carries the account's token, so a redirect elsewhere gets none of it
// (credhttp), and a 60s timeout bounds stalled servers.
var commHTTP = credhttp.Client(&http.Client{Timeout: 60 * time.Second})
