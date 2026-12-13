package chat

import (
	"errors"
	"testing"

	"github.com/monoes/mono-agent/internal/peoplepatch"
)

// delete_person refuses a person marked do-not-contact or whose consent is
// withdrawn: saving them again would start a contactable entry (#1929).
func TestDeletePersonRefusesADoNotContactPerson(t *testing.T) {
	db := newMonoagentTestDB(t)
	redirectBackupDir(t)
	mt := NewMonoagentTools(db.DB, "", "default")
	for id, set := range map[string]string{"p-suppressed": "suppressed = 1", "p-withdrawn": "consent = 'withdrawn'"} {
		seedPerson(t, db, id)
		if _, err := db.DB.Exec(`UPDATE people SET `+set+` WHERE id = ?`, id); err != nil {
			t.Fatal(err)
		}
		if _, err := mt.Execute("delete_person", `{"person_id":"`+id+`"}`); !errors.Is(err, peoplepatch.ErrNotOperator) {
			t.Errorf("delete_person %s = %v, want ErrNotOperator", id, err)
		}
		var n int
		if err := db.DB.QueryRow(`SELECT COUNT(*) FROM people WHERE id = ?`, id).Scan(&n); err != nil || n != 1 {
			t.Errorf("%s was deleted (%d, %v)", id, n, err)
		}
	}
	seedPerson(t, db, "p-normal")
	if _, err := db.DB.Exec(`UPDATE people SET consent = 'unknown' WHERE id = 'p-normal'`); err != nil {
		t.Fatal(err)
	}
	if _, err := mt.Execute("delete_person", `{"person_id":"p-normal"}`); err != nil {
		t.Fatalf("delete_person of a contactable person: %v", err)
	}
}
