package people

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/storage"
)

func TestPeopleDeleteCLI(t *testing.T) {
	cfg, db := newReviewCLITestDB(t)
	if _, err := db.DB.Exec(`INSERT INTO people (id, platform_username, platform, profile_id) VALUES ('p-extra', 'extra-two', 'X', ?)`, cfg.ProfileID); err != nil {
		t.Fatal(err)
	}

	out, err := runPeople(t, cfg, "delete", "p1", "p-extra")
	var res struct{ Deleted int }
	if err != nil || json.Unmarshal([]byte(out), &res) != nil || res.Deleted != 2 {
		t.Fatalf("delete p1 p2 = %q, %v", out, err)
	}
	var n int
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM people WHERE id IN ('p1','p-extra')`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("%d of the deleted people remain (%v)", n, err)
	}
	if _, err := runPeople(t, cfg, "delete", "p1"); err == nil {
		t.Fatal("deleting a person that is gone should fail")
	}
}

// An agent may not delete a person marked do-not-contact or whose consent is
// withdrawn (saving them again would start a contactable entry); the user
// may, and an agent still deletes anyone else (#1929).
func TestPeopleDeleteDoNotContact(t *testing.T) {
	seed := func(t *testing.T) (*testConfig, *storage.Database) {
		cfg, db := newReviewCLITestDB(t)
		for _, q := range []string{
			`UPDATE people SET suppressed = 1 WHERE id = 'p1'`,
			`UPDATE people SET consent = 'withdrawn' WHERE id = 'p2'`,
			`INSERT INTO people (id, platform_username, platform, profile_id) VALUES ('p-normal', 'normal', 'X', '` + cfg.ProfileID + `')`,
		} {
			if _, err := db.DB.Exec(q); err != nil {
				t.Fatal(err)
			}
		}
		return cfg, db
	}
	count := func(t *testing.T, db *storage.Database, id string) int {
		var n int
		if err := db.DB.QueryRow(`SELECT COUNT(*) FROM people WHERE id = ?`, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for _, marker := range notOperatorMarkers {
		t.Run(marker, func(t *testing.T) {
			cfg, db := seed(t)
			t.Setenv(marker, "1")
			for _, id := range []string{"p1", "p2"} {
				if _, err := runPeople(t, cfg, "delete", "p-normal", id); !operatorOnly(err) || !strings.Contains(err.Error(), marker) {
					t.Errorf("delete %s as %s: %v, want exit 3 operator_only", id, marker, err)
				}
				if count(t, db, id) != 1 || count(t, db, "p-normal") != 1 {
					t.Fatalf("a refused delete of %s deleted someone", id)
				}
			}
			if _, err := runPeople(t, cfg, "delete", "p-normal"); err != nil {
				t.Fatalf("delete of a contactable person as %s: %v", marker, err)
			}
		})
	}
	t.Run("operator", func(t *testing.T) {
		cfg, db := seed(t)
		if _, err := runPeople(t, cfg, "delete", "p1", "p2", "p-normal"); err != nil {
			t.Fatal(err)
		}
		if count(t, db, "p1")+count(t, db, "p2")+count(t, db, "p-normal") != 0 {
			t.Fatal("the user's delete left someone")
		}
	})
}
