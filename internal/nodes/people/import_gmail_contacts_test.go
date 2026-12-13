package peoplenodes

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/connections"
	"github.com/monoes/mono-agent/internal/storage"
	"github.com/monoes/mono-agent/internal/testdb"
	"github.com/monoes/mono-agent/internal/vault"
	"github.com/monoes/mono-agent/internal/workflow"
)

// fakeMsg is one message of the fake Gmail account.
type fakeMsg struct {
	id, thread, from string
	at               time.Time
}

// fakeGmail is an httptest Gmail API: users.getProfile, labels.list,
// messages.list (paged) and messages.get (format=metadata only).
type fakeGmail struct {
	t        *testing.T
	self     string
	msgs     []fakeMsg
	pageSize int
	// fail429 is how many metadata reads answer 429 before they succeed.
	fail429 int
	// onGet, when set, runs before each metadata read is answered.
	onGet func(r *http.Request)

	mu    sync.Mutex
	lists []map[string]string // query of each messages.list call
	gets  int
}

func (f *fakeGmail) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer tok" {
		http.Error(w, "no token", http.StatusUnauthorized)
		return
	}
	q := r.URL.Query()
	switch {
	case r.URL.Path == "/profile":
		writeJSON(w, map[string]interface{}{"emailAddress": f.self})
	case r.URL.Path == "/labels":
		writeJSON(w, map[string]interface{}{"labels": []interface{}{
			map[string]interface{}{"id": "INBOX", "name": "INBOX"},
			map[string]interface{}{"id": "Label_7", "name": "Clients"},
		}})
	case r.URL.Path == "/messages":
		f.mu.Lock()
		f.lists = append(f.lists, map[string]string{"q": q.Get("q"), "labelIds": q.Get("labelIds"),
			"maxResults": q.Get("maxResults"), "pageToken": q.Get("pageToken")})
		f.mu.Unlock()
		start, _ := strconv.Atoi(q.Get("pageToken"))
		n, _ := strconv.Atoi(q.Get("maxResults"))
		if f.pageSize > 0 && n > f.pageSize {
			n = f.pageSize
		}
		end := min(start+n, len(f.msgs))
		var page []interface{}
		for _, m := range f.msgs[start:end] {
			page = append(page, map[string]interface{}{"id": m.id, "threadId": m.thread})
		}
		resp := map[string]interface{}{"messages": page}
		if end < len(f.msgs) {
			resp["nextPageToken"] = strconv.Itoa(end)
		}
		writeJSON(w, resp)
	case strings.HasPrefix(r.URL.Path, "/messages/"):
		if q.Get("format") != "metadata" {
			f.t.Errorf("message read with format %q: only metadata may be read", q.Get("format"))
		}
		if got := strings.Join(q["metadataHeaders"], ","); got != "From,Date" {
			f.t.Errorf("metadataHeaders = %q, want From,Date", got)
		}
		if f.onGet != nil {
			f.onGet(r)
		}
		f.mu.Lock()
		f.gets++
		fail := f.gets <= f.fail429
		f.mu.Unlock()
		if fail {
			http.Error(w, "rate limited", http.StatusTooManyRequests)
			return
		}
		id := strings.TrimPrefix(r.URL.Path, "/messages/")
		for _, m := range f.msgs {
			if m.id == id {
				writeJSON(w, map[string]interface{}{
					"id": m.id, "threadId": m.thread,
					"internalDate": strconv.FormatInt(m.at.UnixMilli(), 10),
					"payload": map[string]interface{}{"headers": []interface{}{
						map[string]interface{}{"name": "From", "value": m.from},
						map[string]interface{}{"name": "Date", "value": m.at.Format(time.RFC1123Z)},
					}},
				})
				return
			}
		}
		http.NotFound(w, r)
	default:
		http.NotFound(w, r)
	}
}

func writeJSON(w http.ResponseWriter, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// gmailImportEnv starts f, points the import at it and gives the node a
// migrated database.
func gmailImportEnv(t *testing.T, f *fakeGmail) *sql.DB {
	t.Helper()
	f.t = t
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	prevBase, prevDelay := gmailImportBase, gmailImportRetryDelay
	gmailImportBase = func() string { return srv.URL }
	gmailImportRetryDelay = func(int) time.Duration { return 0 }
	t.Cleanup(func() { gmailImportBase, gmailImportRetryDelay = prevBase, prevDelay })

	path := filepath.Join(t.TempDir(), "people.db")
	testdb.MustSeed(path)
	db, err := storage.NewDatabase(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := db.ApplyMigrations(); err != nil {
		t.Fatal(err)
	}
	SetGlobalPeopleDB(db.DB)
	t.Cleanup(func() { SetGlobalPeopleDB(nil) })
	return db.DB
}

func runGmailImport(ctx context.Context, config map[string]interface{}) ([]workflow.NodeOutput, error) {
	cfg := map[string]interface{}{"access_token": "tok"}
	for k, v := range config {
		cfg[k] = v
	}
	return (&ImportGmailContactsNode{}).Execute(vault.ContextWithProfileID(ctx, "default"), workflow.NodeInput{}, cfg)
}

// bySender indexes the node's main items by email.
func bySender(t *testing.T, out []workflow.NodeOutput) (map[string]map[string]interface{}, map[string]interface{}) {
	t.Helper()
	senders := map[string]map[string]interface{}{}
	var summary map[string]interface{}
	for _, o := range out {
		for _, it := range o.Items {
			switch o.Handle {
			case "main":
				senders[it.JSON["email"].(string)] = it.JSON
			case "summary":
				summary = it.JSON
			}
		}
	}
	if summary == nil {
		t.Fatal("no summary output")
	}
	return senders, summary
}

type storedContact struct {
	platform, username, name, emails, custom, source, consent string
	suppressed                                                int
}

func readContact(t *testing.T, db *sql.DB, id string) storedContact {
	t.Helper()
	var c storedContact
	var name, emails, custom, source sql.NullString
	if err := db.QueryRow(`SELECT platform, platform_username, full_name, emails, custom_fields, source, consent, suppressed
		FROM people WHERE id = ?`, id).Scan(&c.platform, &c.username, &name, &emails, &custom, &source, &c.consent, &c.suppressed); err != nil {
		t.Fatalf("reading person %s: %v", id, err)
	}
	c.name, c.emails, c.custom, c.source = name.String, emails.String, custom.String, source.String
	return c
}

func customFields(t *testing.T, raw string) map[string]interface{} {
	t.Helper()
	m := map[string]interface{}{}
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatalf("custom_fields %q: %v", raw, err)
	}
	return m
}

func countPeople(t *testing.T, db *sql.DB) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM people`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

var t0 = time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)

// mailbox is the default fake account: Alice in two threads (three
// messages), Bob once, the account itself and two automated senders.
func mailbox() *fakeGmail {
	return &fakeGmail{self: "Me@Example.com", msgs: []fakeMsg{
		{"m1", "t1", `"Alice Doe" <Alice@X.com>`, t0.Add(5 * time.Hour)},
		{"m2", "t9", "me@example.com", t0.Add(4 * time.Hour)},
		{"m3", "t1", "Alice <alice@x.com>", t0.Add(3 * time.Hour)},
		{"m4", "t2", "bob@y.com", t0.Add(2 * time.Hour)},
		{"m5", "t3", "alice@x.com", t0.Add(1 * time.Hour)},
		{"m6", "t4", "No Reply <no-reply@shop.com>", t0},
		{"m7", "t5", "MAILER-DAEMON@mx.example.org", t0},
		{"m8", "t6", "undisclosed-recipients:;", t0},
	}}
}

func TestImportGmailGroupsSendersAndCreatesContacts(t *testing.T) {
	db := gmailImportEnv(t, mailbox())
	out, err := runGmailImport(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	senders, summary := bySender(t, out)

	alice := senders["alice@x.com"]
	if alice["action"] != "created" || alice["name"] != "Alice Doe" || alice["thread_count"] != 2 || alice["message_count"] != 3 {
		t.Fatalf("alice = %v", alice)
	}
	if alice["last_message_at"] != t0.Add(5*time.Hour).Format(time.RFC3339) {
		t.Fatalf("alice last_message_at = %v", alice["last_message_at"])
	}
	for addr, reason := range map[string]string{
		"me@example.com":               "the account's own address",
		"no-reply@shop.com":            "automated sender",
		"mailer-daemon@mx.example.org": "automated sender",
	} {
		if s := senders[addr]; s == nil || s["action"] != "skipped" || s["reason"] != reason || s["person_id"] != "" {
			t.Errorf("%s = %v, want skipped (%s)", addr, s, reason)
		}
	}
	if summary["messages_read"] != 8 || summary["created"] != 2 || summary["merged"] != 0 || summary["skipped"] != 3 || summary["no_sender"] != 1 {
		t.Fatalf("summary = %v", summary)
	}
	if countPeople(t, db) != 2 {
		t.Fatalf("people rows = %d, want 2 (alice and bob)", countPeople(t, db))
	}

	c := readContact(t, db, alice["person_id"].(string))
	if c.platform != "GENERIC" || c.username != "alice@x.com" || c.name != "Alice Doe" || c.emails != `["alice@x.com"]` ||
		c.source != "inbox" || c.consent != "unknown" || c.suppressed != 0 {
		t.Fatalf("stored alice = %+v", c)
	}
	cf := customFields(t, c.custom)
	if cf["gmail_last_message_at"] != t0.Add(5*time.Hour).Format(time.RFC3339) || cf["gmail_thread_count"] != "2" || cf["gmail_message_count"] != "3" {
		t.Fatalf("alice custom_fields = %v", cf)
	}
}

func TestImportGmailMergesOntoThePersonHoldingTheAddress(t *testing.T) {
	db := gmailImportEnv(t, mailbox())
	now := time.Now().UTC()
	// A LinkedIn person who already holds Alice's address, has withdrawn
	// consent and a later Gmail sync of a wider search on record.
	if _, err := db.Exec(`INSERT INTO people (id, platform, platform_username, full_name, emails, custom_fields, consent, suppressed, source, profile_id, created_at, updated_at)
		VALUES ('p-alice', 'LINKEDIN', 'alice-doe', 'Alice D.', '["ALICE@x.com"]', '{"crm":"hot","gmail_thread_count":"9","gmail_last_message_at":"2026-12-01T00:00:00Z"}', 'withdrawn', 1, 'crawl', 'default', ?, ?)`, now, now); err != nil {
		t.Fatal(err)
	}
	// Bob as people.sync_outlook_message stores a sender: platform email, no emails list.
	if _, err := db.Exec(`INSERT INTO people (id, platform, platform_username, profile_id, created_at, updated_at)
		VALUES ('p-bob', 'email', 'bob@y.com', 'default', ?, ?)`, now, now); err != nil {
		t.Fatal(err)
	}
	// Another profile's Alice is never touched.
	if _, err := db.Exec(`INSERT INTO profiles (id, name) VALUES ('other', 'other')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO people (id, platform, platform_username, emails, profile_id, created_at, updated_at)
		VALUES ('p-other', 'GENERIC', 'alice@x.com', '["alice@x.com"]', 'other', ?, ?)`, now, now); err != nil {
		t.Fatal(err)
	}

	out, err := runGmailImport(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	senders, summary := bySender(t, out)
	if s := senders["alice@x.com"]; s["action"] != "merged" || s["person_id"] != "p-alice" {
		t.Fatalf("alice = %v", s)
	}
	if s := senders["bob@y.com"]; s["action"] != "merged" || s["person_id"] != "p-bob" {
		t.Fatalf("bob = %v", s)
	}
	if summary["created"] != 0 || summary["merged"] != 2 || countPeople(t, db) != 3 {
		t.Fatalf("summary = %v, people = %d", summary, countPeople(t, db))
	}

	a := readContact(t, db, "p-alice")
	if a.name != "Alice D." || a.consent != "withdrawn" || a.suppressed != 1 || a.source != "crawl" || a.emails != `["ALICE@x.com"]` {
		t.Fatalf("merged alice = %+v: name, consent, suppression, source and emails must stay", a)
	}
	cf := customFields(t, a.custom)
	if cf["crm"] != "hot" || cf["gmail_thread_count"] != "9" || cf["gmail_message_count"] != "3" ||
		cf["gmail_last_message_at"] != "2026-12-01T00:00:00Z" {
		t.Fatalf("merged alice custom_fields = %v: other fields kept, counts and time never moved back", cf)
	}
	b := readContact(t, db, "p-bob")
	if b.platform != "email" || b.emails != `["bob@y.com"]` || b.consent != "unknown" {
		t.Fatalf("merged bob = %+v", b)
	}
	if o := readContact(t, db, "p-other"); o.custom != "" {
		t.Fatalf("another profile's person was changed: %+v", o)
	}
}

func TestImportGmailDryRunWritesNothing(t *testing.T) {
	db := gmailImportEnv(t, mailbox())
	now := time.Now().UTC()
	if _, err := db.Exec(`INSERT INTO people (id, platform, platform_username, emails, profile_id, created_at, updated_at)
		VALUES ('p-bob', 'GENERIC', 'bob@y.com', '["bob@y.com"]', 'default', ?, ?)`, now, now); err != nil {
		t.Fatal(err)
	}
	out, err := runGmailImport(context.Background(), map[string]interface{}{"dry_run": true})
	if err != nil {
		t.Fatal(err)
	}
	senders, summary := bySender(t, out)
	if s := senders["alice@x.com"]; s["action"] != "created" || s["person_id"] != "" {
		t.Fatalf("alice = %v", s)
	}
	if s := senders["bob@y.com"]; s["action"] != "merged" || s["person_id"] != "p-bob" {
		t.Fatalf("bob = %v", s)
	}
	if summary["dry_run"] != true || countPeople(t, db) != 1 {
		t.Fatalf("summary = %v, people = %d", summary, countPeople(t, db))
	}
	if b := readContact(t, db, "p-bob"); b.custom != "" {
		t.Fatalf("dry run changed bob: %+v", b)
	}
}

func TestImportGmailPagesAndPassesQueryAndLabel(t *testing.T) {
	f := mailbox()
	f.pageSize = 3
	gmailImportEnv(t, f)
	out, err := runGmailImport(context.Background(), map[string]interface{}{
		"query": "newer_than:1y", "label": "clients", "max_messages": float64(7),
	})
	if err != nil {
		t.Fatal(err)
	}
	_, summary := bySender(t, out)
	if summary["messages_read"] != 7 {
		t.Fatalf("messages_read = %v, want 7", summary["messages_read"])
	}
	want := []map[string]string{
		{"q": "newer_than:1y", "labelIds": "Label_7", "maxResults": "7", "pageToken": ""},
		{"q": "newer_than:1y", "labelIds": "Label_7", "maxResults": "4", "pageToken": "3"},
		{"q": "newer_than:1y", "labelIds": "Label_7", "maxResults": "1", "pageToken": "6"},
	}
	if fmt.Sprint(f.lists) != fmt.Sprint(want) {
		t.Fatalf("list calls = %v\nwant %v", f.lists, want)
	}
}

func TestImportGmailUnknownLabelFails(t *testing.T) {
	db := gmailImportEnv(t, mailbox())
	if _, err := runGmailImport(context.Background(), map[string]interface{}{"label": "Nope"}); err == nil || !strings.Contains(err.Error(), `label "Nope" not found`) {
		t.Fatalf("err = %v", err)
	}
	if countPeople(t, db) != 0 {
		t.Fatal("a failed import wrote people")
	}
}

func TestImportGmailRetriesRateLimit(t *testing.T) {
	f := mailbox()
	f.fail429 = 2
	gmailImportEnv(t, f)
	out, err := runGmailImport(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, summary := bySender(t, out); summary["messages_read"] != 8 {
		t.Fatalf("summary = %v", summary)
	}
}

func TestImportGmailCancelledWritesNothing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f := mailbox()
	f.onGet = func(r *http.Request) {
		cancel()
		<-r.Context().Done()
	}
	db := gmailImportEnv(t, f)
	_, err := runGmailImport(ctx, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if countPeople(t, db) != 0 {
		t.Fatal("a cancelled import wrote people")
	}
}

func TestImportGmailNeedsAToken(t *testing.T) {
	gmailImportEnv(t, mailbox())
	_, err := (&ImportGmailContactsNode{}).Execute(vault.ContextWithProfileID(context.Background(), "default"),
		workflow.NodeInput{}, map[string]interface{}{})
	if err == nil || !strings.Contains(err.Error(), "access_token is required") {
		t.Fatalf("err = %v", err)
	}
}

func TestGmailImportMax(t *testing.T) {
	for _, tc := range []struct {
		in     interface{}
		want   int
		capped bool
		bad    bool
	}{
		{nil, 500, false, false}, {float64(0), 500, false, false}, {float64(20), 20, false, false},
		{"40", 40, false, false}, {9000, 5000, true, false}, {-1, 0, false, true}, {"x", 0, false, true},
	} {
		got, capped, err := gmailImportMax(tc.in)
		if (err != nil) != tc.bad || got != tc.want || capped != tc.capped {
			t.Errorf("gmailImportMax(%v) = %d, %v, %v", tc.in, got, capped, err)
		}
	}
}

func TestIsAutomatedSender(t *testing.T) {
	for addr, want := range map[string]bool{
		"noreply@a.com": true, "no-reply@a.com": true, "noreply-billing@a.com": true, "donotreply@a.com": true,
		"mailer-daemon@a.com": true, "postmaster@a.com": true, "notifications@github.com": true,
		"notifications+x@a.com": true, "alice@a.com": false, "reply@a.com": false, "news@a.com": false,
	} {
		if got := isAutomatedSender(addr); got != want {
			t.Errorf("isAutomatedSender(%q) = %v, want %v", addr, got, want)
		}
	}
}

// A run takes only a Gmail (or Google umbrella) connection for this node:
// the platform comes from its schema's credential_platform.
func TestImportGmailTakesOnlyAGmailConnection(t *testing.T) {
	node := &ImportGmailContactsNode{}
	for _, platform := range []string{"gmail", "google"} {
		use := &workflow.CredentialUse{Name: "acct", Platform: platform}
		if err := workflow.CheckCredentialPlatform(node, use, map[string]interface{}{}); err != nil {
			t.Errorf("%s connection refused: %v", platform, err)
		}
	}
	use := &workflow.CredentialUse{Name: "work mail", Platform: "outlook"}
	if err := workflow.CheckCredentialPlatform(node, use, map[string]interface{}{}); !errors.Is(err, connections.ErrPlatformMismatch) {
		t.Fatalf("outlook connection: err = %v, want a platform mismatch", err)
	}
}
