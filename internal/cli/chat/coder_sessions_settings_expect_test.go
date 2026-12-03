package chat

import (
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/ai"
	"github.com/monoes/mono-agent/internal/coderhost"
)

// `settings set --expect DIGEST` is a compare-and-set on the settings a caller judged a patch against (the app's dialog for a
// change that widens autonomy): a write is refused when the stored settings are not those, and `settings get` shows the digest.
func TestSettingsSetExpectIsACompareAndSet(t *testing.T) {
	f := newToggleFixture(t)
	base, _, code := f.run(t, f.cfg, "settings", "get", f.conv.ID)
	if code != 0 || len(base.Digest) != 64 {
		t.Fatalf("get: exit %d digest %q", code, base.Digest)
	}
	// the operator's own window changes the autonomy after the dialog read the settings
	if _, out, code := f.run(t, f.cfg, "settings", "set", f.conv.ID, "--patch", `{"autonomy_preset":"decide-and-log"}`); code != 0 {
		t.Fatalf("the first write: %d %s", code, out)
	}
	_, out, code := f.run(t, f.cfg, "settings", "set", f.conv.ID, "--patch", `{"autonomy_preset":"ask-always","checkin_minutes":45}`, "--expect", base.Digest)
	if code == 0 || !strings.Contains(out, "changed since") {
		t.Fatalf("a write against a stale baseline was taken: exit %d %s", code, out)
	}
	now, _, _ := f.run(t, f.cfg, "settings", "get", f.conv.ID)
	if now.Settings.AutonomyPreset != "decide-and-log" || now.Settings.CheckinMinutes == 45 {
		t.Fatalf("a refused write changed the settings: %+v", now.Settings)
	}
	// with the current digest it goes through, and the answer carries the new digest
	v, out, code := f.run(t, f.cfg, "settings", "set", f.conv.ID, "--patch", `{"autonomy_preset":"ask-always"}`, "--expect", now.Digest)
	if code != 0 || v.Settings.AutonomyPreset != "ask-always" || v.Digest == now.Digest || v.Digest == "" {
		t.Fatalf("a write against the current baseline: exit %d %s", code, out)
	}
	// without --expect the operator's terminal keeps working as before
	if _, out, code := f.run(t, f.cfg, "settings", "set", f.conv.ID, "--patch", `{"checkin_minutes":50}`); code != 0 {
		t.Fatalf("no --expect: %d %s", code, out)
	}
	// --expect with nothing to compare is a mistake, not a silent pass
	if _, _, code := f.run(t, f.cfg, "settings", "set", f.conv.ID, "--unattended", "false", "--expect", now.Digest); code == 0 {
		t.Error("--expect without a settings change was accepted")
	}
}

// `settings get` shows the check-in limit the host applies now: below the boss of a live open-ended run with a budget, the
// run's backstop; below one with no budget, checkin_limit; below a run that is not live, none (the lead waits).
func TestSettingsViewShowsTheEffectiveCheckinLimitBelowARun(t *testing.T) {
	r := newSteerRig(t, true)
	store := openTestChatStore(t, r.dbPath)
	lead := seedConv(t, store, r.db, ai.AccessFull, "2026-10-22T10:00:03Z")
	cs := coderhost.NewStore(r.db)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := r.db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	var boss int64
	if err := r.db.QueryRow(`SELECT id FROM task_sessions WHERE conversation_id = ?`, r.bossCon.ID).Scan(&boss); err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE task_sessions SET state = 'running', budget_usd = 10 WHERE id = ?`, boss)
	if err := cs.SetRole("default", r.bossCon.ID, "master", ""); err != nil {
		t.Fatal(err)
	}
	if err := cs.SetBudget("default", r.bossCon.ID, 10); err != nil {
		t.Fatal(err)
	}
	if err := cs.SetRole("default", lead.ID, "child", r.bossCon.ID); err != nil {
		t.Fatal(err)
	}
	if err := cs.SetBudget("default", lead.ID, 2); err != nil {
		t.Fatal(err)
	}
	if err := cs.SetUnattended("default", lead.ID, true); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO task_sessions (profile_id, conversation_id, title, goal, access_level, max_tasks, max_depth, max_retries, created_by, created_at, updated_at, kind, parent_session_id, state)
		VALUES ('default', ?, 'lead', '', 'full', 10, 3, 2, 'you', '2026-10-22T10:00:00Z', '2026-10-22T10:00:00Z', 'mission', ?, 'running')`, lead.ID, boss)
	get := func() checkinView {
		t.Helper()
		out, code := runSessionsCLI(t, r.cfg, "settings", "get", lead.ID)
		var v sessionSettingsView
		decodeChatJSON(t, out, &v)
		if code != 0 || v.Checkin == nil {
			t.Fatalf("get: exit %d %s", code, out)
		}
		return *v.Checkin
	}
	if v := get(); v.Limit != coderhost.RunCheckinBackstop || v.Waiting {
		t.Fatalf("below a bounded live run: %+v", v)
	}
	exec(`UPDATE task_sessions SET budget_usd = 0 WHERE id = ?`, boss)
	settings, _ := cs.GetSettings("default", lead.ID)
	if v := get(); v.Limit != settings.CheckinLimit || v.Waiting {
		t.Fatalf("below a live run with no budget: %+v", v)
	}
	exec(`UPDATE doomsday_runs SET state = 'stop-requested' WHERE profile = 'default'`)
	if v := get(); v.Limit != 0 || !v.Waiting {
		t.Fatalf("below a run that is not live: %+v", v)
	}
}
