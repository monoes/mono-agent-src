package hilsend

import (
	"path/filepath"
	"testing"

	"github.com/monoes/mono-agent/internal/storage"
)

func TestStorePerson_ScopedToProfileAndMatchesEmailsColumn(t *testing.T) {
	db, err := storage.NewDatabase(filepath.Join(t.TempDir(), "hil.db"))
	if err != nil {
		t.Fatalf("NewDatabase: %v", err)
	}
	defer db.Close()
	if err := db.ApplyMigrations(); err != nil {
		t.Fatalf("ApplyMigrations: %v", err)
	}

	// Seed a contact only in profile p2 (both email and social handle).
	if _, err := db.DB.Exec(`
		INSERT INTO people (id, profile_id, platform, platform_username, full_name, contact_details, emails)
		VALUES ('p2-email', 'p2', 'GENERIC', 'ada-p2', 'Secret Client Of P2', 'ada@example.test', '["ada@example.test"]'),
		       ('p2-social', 'p2', 'linkedin', 'jdoe', 'Secret LinkedIn P2', '', '[]')
	`); err != nil {
		t.Fatalf("seed p2: %v", err)
	}

	stP1 := Store{DB: db.DB, Profile: "p1"}

	// Profile p1 must NOT match p2's email or social contact.
	gotEmail := stP1.person(target{action: ActionEmail}, "comm.gmail", Recipient{Name: "ada@example.test"})
	if gotEmail.PersonID != "" || gotEmail.PersonName != "" {
		t.Fatalf("p1 email lookup leaked p2 contact: %+v", gotEmail)
	}
	gotSocial := stP1.person(target{action: ActionDM, channel: "linkedin"}, "linkedin.send_message", Recipient{Name: "jdoe"})
	if gotSocial.PersonID != "" || gotSocial.PersonName != "" {
		t.Fatalf("p1 social lookup leaked p2 contact: %+v", gotSocial)
	}

	// Now add contacts in p1 using people.emails and platform='email'.
	if _, err := db.DB.Exec(`
		INSERT INTO people (id, profile_id, platform, platform_username, full_name, contact_details, emails)
		VALUES ('p1-emails-col', 'p1', 'GENERIC', 'bob-p1', 'Bob Work', '', '["bob@example.test"]'),
		       ('p1-email-plat', 'p1', 'email', 'carol@example.test', 'Carol Mailbox', '', '[]')
	`); err != nil {
		t.Fatalf("seed p1: %v", err)
	}

	gotBob := stP1.person(target{action: ActionEmail}, "comm.gmail", Recipient{Name: "Bob <bob@example.test>"})
	if gotBob.PersonID != "p1-emails-col" || gotBob.PersonName != "Bob Work" {
		t.Fatalf("p1 emails column lookup = %+v, want p1-emails-col / Bob Work", gotBob)
	}
	gotCarol := stP1.person(target{action: ActionEmail}, "comm.gmail", Recipient{Name: "CAROL@example.test"})
	if gotCarol.PersonID != "p1-email-plat" || gotCarol.PersonName != "Carol Mailbox" {
		t.Fatalf("p1 platform=email lookup = %+v, want p1-email-plat / Carol Mailbox", gotCarol)
	}
}
