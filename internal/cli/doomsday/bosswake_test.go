package doomsday

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/coderhost"
)

// The boss the real start made is woken by the host's check-in on its timer; after the wake-ups that find nothing new the
// host stops waking it, and the status text the CLI prints says so.
func TestTheStartedBossIsWokenThenPausedAndStatusSaysSo(t *testing.T) {
	r := newRealChat(t)
	if out, err := r.start(t); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	var session int64
	var conv string
	if err := r.db.QueryRow(`SELECT id, conversation_id FROM task_sessions WHERE profile_id = 'p1' AND doomsday_charter_id <> ''`).Scan(&session, &conv); err != nil {
		t.Fatal(err)
	}
	turn := func(id string, at time.Time) {
		ts := at.UTC().Format(time.RFC3339Nano)
		if _, err := r.db.Exec(`INSERT INTO ai_chat_turns (id, conversation_id, profile_id, owner_instance_id, prompt, status, reason, last_committed_seq, created_at, updated_at)
			VALUES (?, ?, 'p1', 'host-x', 'x', 'completed', '', 0, ?, ?)`, id, conv, ts, ts); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	turn("t-first", now.Add(-time.Hour)) // the first turn the start queued, done
	h := &coderhost.Host{Store: coderhost.NewStore(r.db)}
	h.CheckinPassForTest(t, now)
	wakes := 0
	for i := 0; i < 10; i++ {
		now = now.Add(31 * time.Minute)
		h.CheckinPassForTest(t, now)
		rows, err := r.db.Query(`SELECT id, turn_id, message FROM coder_session_commands WHERE profile_id = 'p1' AND conversation_id = ? AND status = 'pending'`, conv)
		if err != nil {
			t.Fatal(err)
		}
		type cmd struct {
			id         int64
			turn, text string
		}
		var got []cmd
		for rows.Next() {
			var c cmd
			if err := rows.Scan(&c.id, &c.turn, &c.text); err != nil {
				t.Fatal(err)
			}
			got = append(got, c)
		}
		rows.Close()
		if len(got) == 0 {
			break
		}
		for _, c := range got {
			if !strings.HasPrefix(c.turn, coderhost.CheckinTurnPrefix) || !strings.Contains(c.text, "[CHECK-IN] Boss wake-up") {
				t.Fatalf("not a boss wake: %+v", c)
			}
			if _, err := r.db.Exec(`UPDATE coder_session_commands SET status = 'done' WHERE id = ?`, c.id); err != nil {
				t.Fatal(err)
			}
			turn(c.turn, now.Add(time.Minute))
			wakes++
		}
		now = now.Add(time.Minute)
	}
	if wakes != 1+coderhost.MaxBossIdleWakes {
		t.Fatalf("wakes = %d, want %d", wakes, 1+coderhost.MaxBossIdleWakes)
	}
	if p, err := coderhost.NewStore(r.db).BossWakePaused("p1", session); err != nil || !p {
		t.Fatalf("no open pause item for the boss: %v %v", p, err)
	}
	ms, err := r.w.ModelSpendOf(context.Background())
	if err != nil || ms == nil || !ms.BossPaused {
		t.Fatalf("the model spend does not say the boss is paused: %+v %v", ms, err)
	}
	var b bytes.Buffer
	writeModelSpend(&b, ms)
	if !strings.Contains(b.String(), "the boss is paused: 3 wake-ups in a row found nothing new") {
		t.Fatalf("the status text: %s", b.String())
	}
}
