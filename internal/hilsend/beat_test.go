package hilsend

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

// While an approved send runs, its process marks the item alive, so a card
// reads that it is still being sent however long it takes (Payload.AliveAt);
// once the send ends nothing marks it any more.
func TestAnApprovedSendIsMarkedAliveWhileItRuns(t *testing.T) {
	asAgent(t)
	db := testDB(t)
	id := queueEmail(t, db)
	st := Store{db, "p1"}
	old := beatEvery
	beatEvery = 20 * time.Millisecond
	t.Cleanup(func() { beatEvery = old })
	long := "2020-01-01 00:00:00"
	if p, err := st.Get(context.Background(), id); err != nil || p.AliveAt != "" {
		t.Fatalf("a pending item says it is being sent: %+v %v", p, err)
	}
	var during Payload
	run := func(ctx context.Context, _ Run) (json.RawMessage, error) {
		// The send has run for long: the beat moves its time on.
		if _, err := db.Exec(`UPDATE hil_pending SET updated_at = ? WHERE id = ?`, long, id); err != nil {
			t.Error(err)
		}
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
			p, err := st.Get(ctx, id)
			if err != nil {
				t.Error(err)
				break
			}
			if during = p; p.AliveAt != "" && p.AliveAt != "2020-01-01T00:00:00Z" {
				break
			}
		}
		return json.RawMessage(`{}`), nil
	}
	p, err := Resolve(context.Background(), st, id, true, Edit{}, false, run)
	if err != nil || p.State != StateSent {
		t.Fatalf("%+v %v", p, err)
	}
	alive, err := time.Parse(time.RFC3339, during.AliveAt)
	if during.State != StateApproved || err != nil || time.Since(alive) > time.Minute {
		t.Fatalf("while sending: state %s, aliveAt %q %v", during.State, during.AliveAt, err)
	}
	if p, err := st.Get(context.Background(), id); err != nil || p.AliveAt != "" {
		t.Fatalf("a sent item says it is being sent: %+v %v", p, err)
	}
	// The beat stopped with the send: it marks no row any more.
	if _, err := db.Exec(`UPDATE hil_pending SET status = 'sending', updated_at = ? WHERE id = ?`, long, id); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * beatEvery)
	if p, err := st.Get(context.Background(), id); err != nil || p.AliveAt != "2020-01-01T00:00:00Z" {
		t.Fatalf("after the send ended: %q %v", p.AliveAt, err)
	}
}
