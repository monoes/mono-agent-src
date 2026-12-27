package peoplenodes

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/vault"
	"github.com/monoes/mono-agent/internal/workflow"
)

func setupWALFileDB(t *testing.T) (*sql.DB, *sql.DB) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "people_concurrent.db")
	dsn := path + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)"
	db1, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatalf("open db1: %v", err)
	}
	t.Cleanup(func() { db1.Close() })
	_, err = db1.Exec(`CREATE TABLE people (
		id TEXT PRIMARY KEY,
		platform_username TEXT NOT NULL,
		platform TEXT NOT NULL,
		full_name TEXT,
		image_url TEXT,
		contact_details TEXT,
		website TEXT,
		content_count INTEGER,
		follower_count INTEGER,
		following_count INTEGER,
		introduction TEXT,
		is_verified INTEGER DEFAULT 0,
		category TEXT,
		job_title TEXT,
		headline TEXT,
		location TEXT,
		about TEXT,
		experience TEXT,
		education TEXT,
		profile_details TEXT,
		profile_url TEXT,
		emails TEXT, phones TEXT, address TEXT, city TEXT, country TEXT, company TEXT,
		external_id TEXT, custom_fields TEXT, source TEXT,
		kind TEXT NOT NULL DEFAULT 'person',
		consent TEXT NOT NULL DEFAULT 'unknown', consent_at TIMESTAMP, suppressed INTEGER NOT NULL DEFAULT 0,
		profile_id TEXT NOT NULL DEFAULT 'default',
		created_at DATETIME,
		updated_at DATETIME,
		UNIQUE(platform_username, platform, profile_id)
	);
	CREATE TABLE ticks (id INTEGER PRIMARY KEY AUTOINCREMENT, v INTEGER);`)
	if err != nil {
		t.Fatalf("create tables: %v", err)
	}

	db2, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatalf("open db2: %v", err)
	}
	t.Cleanup(func() { db2.Close() })
	return db1, db2
}

// Regression test for storage-perf-1: people.save and writeGmailSenders must
// take the SQLite write lock before their first read (BEGIN IMMEDIATE via
// dbconn.WithWriteTx) so a concurrent committer on another connection never
// triggers SQLITE_BUSY_SNAPSHOT ("database is locked").
func TestPeopleSaveAndGmailImportSurviveConcurrentCommits(t *testing.T) {
	db1, db2 := setupWALFileDB(t)
	prevDB := globalPeopleDB
	SetGlobalPeopleDB(db1)
	defer SetGlobalPeopleDB(prevDB)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Competing writer commits a small row on a tight loop.
	var commits atomic.Int64
	started := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		first := true
		for ctx.Err() == nil {
			if _, err := db2.ExecContext(ctx, `INSERT INTO ticks(v) VALUES (1)`); err == nil {
				commits.Add(1)
				if first {
					first = false
					close(started)
				}
			}
			time.Sleep(500 * time.Microsecond)
		}
		if first {
			close(started)
		}
	}()
	<-started

	runCtx := vault.ContextWithProfileID(ctx, "work")
	node := &PeopleSaveNode{}
	for i := 0; i < 80; i++ {
		_, err := node.Execute(runCtx, workflow.NodeInput{
			Items: []workflow.Item{
				workflow.NewItem(map[string]interface{}{
					"profile_url": fmt.Sprintf("https://www.linkedin.com/in/user-%d", i),
					"full_name":   fmt.Sprintf("User %d", i),
					"emails":      []string{fmt.Sprintf("user-%d@example.com", i)},
				}),
			},
		}, map[string]interface{}{"match_on": "email"})
		if err != nil {
			t.Fatalf("people.save iteration %d failed under concurrent commits: %v", i, err)
		}
	}

	for i := 0; i < 40; i++ {
		senders := []*gmailSenderAgg{
			{
				GmailImportSender: GmailImportSender{
					Email:         fmt.Sprintf("sender-%d@example.com", i),
					Name:          fmt.Sprintf("Sender %d", i),
					ThreadCount:   1,
					MessageCount:  2,
					LastMessageAt: time.Now().UTC(),
				},
			},
		}
		if err := writeGmailSenders(ctx, db1, "work", "me@example.com", senders, false); err != nil {
			t.Fatalf("writeGmailSenders iteration %d failed under concurrent commits: %v", i, err)
		}
	}

	cancel()
	<-done
	if commits.Load() == 0 {
		t.Fatal("expected competing writer to commit at least once")
	}
}
