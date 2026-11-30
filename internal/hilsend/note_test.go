package hilsend

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/secrets"
)

// A rejection's note is stored on the item without moving its digest; a note
// too long, or on an approval, decides nothing.
func TestRejectionNote(t *testing.T) {
	asAgent(t)
	db := testDB(t)
	id := queueEmail(t, db)
	asOperator(t)
	st := Store{db, "p1"}
	ctx := context.Background()
	digest := func() string {
		var ro, ed, nc string
		if err := db.QueryRow(`SELECT readonly_data, editable_data, node_config FROM hil_pending WHERE id = ?`, id).Scan(&ro, &ed, &nc); err != nil {
			t.Fatal(err)
		}
		return Digest(ro, ed, nc)
	}
	before := digest()
	run := &fakeRunner{}

	if _, err := Resolve(ctx, st, id, false, Edit{Note: strings.Repeat("é", MaxNoteRunes+1)}, false, run.run); !errors.Is(err, ErrNoteTooLong) {
		t.Fatalf("a long note: %v", err)
	}
	if _, err := Resolve(ctx, st, id, true, Edit{Note: "why"}, false, run.run); !errors.Is(err, ErrNoteOnApproval) {
		t.Fatalf("a note on an approval: %v", err)
	}
	if p, err := st.Get(ctx, id); err != nil || p.State != StatePending || len(run.calls) != 0 {
		t.Fatalf("a refused decision changed the item: %+v %v", p, err)
	}
	p, err := Resolve(ctx, st, id, false, Edit{Note: "  too pushy  ", IfDigest: before}, false, run.run)
	if err != nil || p.State != StateRejected || p.Note != "too pushy" || len(run.calls) != 0 {
		t.Fatalf("reject: %+v %v", p, err)
	}
	if got, err := st.Get(ctx, id); err != nil || got.Note != "too pushy" {
		t.Fatalf("stored note: %+v %v", got, err)
	}
	if digest() != before {
		t.Fatal("the note moved the card's digest")
	}
	// Deciding again changes nothing, the note included.
	if p, err = Resolve(ctx, st, id, false, Edit{Note: "another"}, false, run.run); err != nil || p.Note != "too pushy" {
		t.Fatalf("a second rejection: %+v %v", p, err)
	}
}

// A note holds no value of a secret agent access covers: the agent reads it.
func TestRejectionNoteMasksGrantedSecrets(t *testing.T) {
	f := newHeldFix(t, secrets.AccessGrant{AnyHost: true})
	id := f.hold(t, "hello")
	p, err := Resolve(context.Background(), f.st, id, false, Edit{Note: "never post " + heldValue + " again"}, false, (&fakeRunner{}).run)
	if err != nil || p.State != StateRejected || p.Note != "never post *** again" {
		t.Fatalf("reject: %+v %v", p, err)
	}
	if strings.Contains(f.everything(t), heldValue) {
		t.Fatal("the secret was stored with the note")
	}
}
