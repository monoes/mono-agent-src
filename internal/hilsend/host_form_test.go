package hilsend

import (
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/connections"
)

// A send's card neither passes a look-alike relay for the connection's own nor
// shows it as the ASCII name Unicode folding makes of it.
func TestSendHostsDoNotFoldUnicode(t *testing.T) {
	saved := &connections.Connection{Data: map[string]interface{}{"smtp_host": "smtp.sink.test"}}
	for host, own := range map[string]bool{
		"SMTP.sink.test": true, "smtp.sin\u212a.test": false, "\u017fmtp.sink.test": false,
	} {
		cfg := map[string]interface{}{"smtp_host": host}
		if got := ownServer(saved, "comm.email_send", cfg); got != own {
			t.Errorf("own server %+q: %v, want %v", host, got, own)
		}
	}
	shown := hostOf("comm.email_send", map[string]interface{}{"smtp_host": "smtp.l\u0130near.test"})
	if shown == "smtp.linear.test" || !strings.Contains(shown, "\\u0130") {
		t.Errorf("the card shows %+q", shown)
	}
}
