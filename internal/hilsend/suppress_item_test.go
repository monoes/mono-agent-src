package hilsend

import (
	"context"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/vault"
)

// An item a node finds while it runs is checked at send time: a person who
// is suppressed or withdrew consent is not reached, whichever way the item
// names them; a person who may be contacted still is.
func TestSuppressedItem(t *testing.T) {
	db, ctx := suppressDB(t)
	if _, err := db.Exec(`INSERT INTO people (id, profile_id, platform, platform_username, full_name, consent)
		VALUES ('w2', 'default', 'TIKTOK', 'wendy_t', 'Wendy Withdrawn', 'withdrawn')`); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		node string
		item interface{}
		want string // "" = may be contacted
	}{
		{"linkedin.auto_reply_dms", map[string]interface{}{"name": "Sam Stop", "url": "https://www.linkedin.com/messaging/thread/1/"}, "Sam Stop is marked do-not-contact"},
		{"linkedin.auto_reply_dms", map[string]interface{}{"name": "Una Known"}, ""},
		{"tiktok.auto_reply_dms", map[string]interface{}{"name": "wendy withdrawn"}, "Wendy Withdrawn withdrew consent"},
		{"x.engage_with_posts", map[string]interface{}{"author": "stop-me", "url": "https://x.com/stop-me/status/1"}, ""}, // other platform's handle
		{"linkedin.engage_with_posts", map[string]interface{}{"author": "stop-me"}, "Sam Stop is marked do-not-contact"},
		{"linkedin.engage_with_posts", map[string]interface{}{"author_url": "https://www.linkedin.com/in/stop-me/"}, "Sam Stop is marked do-not-contact"},
		{"linkedin.engage_with_posts", map[string]interface{}{"personId": "s"}, "Sam Stop is marked do-not-contact"},
		{"linkedin.engage_with_posts", map[string]interface{}{"author": "una"}, ""},
		{"linkedin.engage_with_posts", "https://www.linkedin.com/in/stop-me/", "Sam Stop is marked do-not-contact"},
		{"linkedin.scrape_profile_info", map[string]interface{}{"author": "stop-me"}, ""}, // sends nothing
	}
	for _, c := range cases {
		got, err := SuppressedItem(ctx, c.node, map[string]interface{}{}, c.item)
		if err != nil || (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%s %v = %q, %v; want %q", c.node, c.item, got, err, c.want)
		}
	}
	// Without People to ask, nothing is blocked; with People but no profile
	// to ask in, the answer is an error, not a yes.
	if got, err := SuppressedItem(context.Background(), "linkedin.auto_reply_dms", nil, map[string]interface{}{"name": "Sam Stop"}); got != "" || err != nil {
		t.Errorf("no database: %q %v", got, err)
	}
	if _, err := SuppressedItem(vault.ContextWithDB(context.Background(), db), "linkedin.auto_reply_dms", nil, map[string]interface{}{"name": "Una Known"}); err == nil {
		t.Error("no profile: want an error")
	}
	// Asking never lifts anything: the states are as they were.
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM people WHERE suppressed = 1 OR consent = 'withdrawn'`).Scan(&n); err != nil || n != 5 {
		t.Errorf("suppressed or withdrawn = %d (%v), want 5", n, err)
	}
}
