package task

import (
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/coderhost"
	"github.com/monoes/mono-agent/internal/missionpursuit"
)

// readyFacts is a world in which nothing is missing but the person's own consent.
func readyInput(mut func(in *readinessInput, f *missionpursuit.LiveFacts)) readinessInput {
	f := missionpursuit.LiveFacts{HostOn: true, JudgePin: "claude/haiku@4", WakeCapUSD: 2, BudgetKnown: true, LeadCapped: true}
	in := readinessInput{Session: 7, HostFound: true, HostAlive: true, Host: coderhost.PursuitHostInfo{Enabled: true, Pin: "claude/haiku@4", WakeCapUSD: 2}}
	in.View = missionpursuit.Readiness{Chat: "chat1", GoalFound: true, Limits: missionpursuit.AwayLimits{ParkedMax: 3, Pct: 20, Wakes: 6}}
	in.View.Goal = missionpursuit.Goal{State: "proposed", Hash: strings.Repeat("a", 64),
		Criteria: []missionpursuit.StoredCriterion{{Criterion: missionpursuit.Criterion{Kind: missionpursuit.KindRubric, Spec: "it works"}}}}
	if mut != nil {
		mut(&in, &f)
	}
	in.View.Consent = missionpursuit.ConsentOf(in.Session, in.View.Chat, in.View.Goal, in.View.Limits, f)
	return in
}

func itemOf(t *testing.T, d readinessDoc, id string) readinessItem {
	t.Helper()
	for _, it := range d.Items {
		if it.ID == id {
			return it
		}
	}
	t.Fatalf("no item %q in %+v", id, d.Items)
	return readinessItem{}
}

func TestReadinessItemsEachNameTheirExactFix(t *testing.T) {
	t.Parallel()
	cmdCrit := missionpursuit.StoredCriterion{Criterion: missionpursuit.Criterion{Kind: "command", Spec: "go test ./..."}}
	cases := []struct {
		name    string
		mut     func(*readinessInput, *missionpursuit.LiveFacts)
		item    string
		status  string
		detail  string // a word the detail must carry
		fix     string // a word the fix must carry
		blocker string
	}{
		{"all set", nil, ItemHostLoop, itemOK, "pursuit loop on", "", ""},
		{"host not running", func(in *readinessInput, f *missionpursuit.LiveFacts) { in.HostAlive, f.HostOn = false, false }, ItemHostLoop, itemMissing, "not running", "MONOAGENT_PURSUIT_JUDGE", "host-off"},
		{"no host published", func(in *readinessInput, f *missionpursuit.LiveFacts) {
			in.HostFound, in.HostAlive, f.HostOn = false, false, false
		}, ItemHostLoop, itemMissing, "no coder host", "coder host run", "host-off"},
		{"host running, loop off", func(in *readinessInput, f *missionpursuit.LiveFacts) { in.Host.Enabled, f.HostOn = false, false }, ItemHostLoop, itemMissing, "loop OFF", "coder host stop", "host-off"},
		{"host info invalid", func(in *readinessInput, f *missionpursuit.LiveFacts) { f.HostInvalid = true }, ItemHostLoop, itemMissing, "not a usable value", "restart", "host-info-invalid"},
		{"loop on by default but idle: judge-pin missing", func(in *readinessInput, f *missionpursuit.LiveFacts) {
			in.Host = coderhost.PursuitHostInfo{Missing: coderhost.PursuitMissingJudgePin, Reason: "judge-pin missing: x"}
			f.HostOn = false
		}, ItemHostLoop, itemMissing, "judge-pin missing", "coder host pursuit judge set RUNTIME/MODEL", "host-off"},
		{"judge item says the same when idle", func(in *readinessInput, f *missionpursuit.LiveFacts) {
			in.Host = coderhost.PursuitHostInfo{Missing: coderhost.PursuitMissingJudgePin}
			f.HostOn = false
		}, ItemJudgePin, itemMissing, "no judge model is chosen", "coder host pursuit judge set", "host-off"},
		{"operator turned it off (saved)", func(in *readinessInput, f *missionpursuit.LiveFacts) {
			in.Host = coderhost.PursuitHostInfo{OperatorOff: true, OffSource: "saved", Reason: "turned off"}
			f.HostOn = false
		}, ItemHostLoop, itemMissing, "operator turned the pursuit loop off", "coder host pursuit on", "host-off"},
		{"operator turned it off (env)", func(in *readinessInput, f *missionpursuit.LiveFacts) {
			in.Host = coderhost.PursuitHostInfo{OperatorOff: true, OffSource: "env", Reason: "turned off"}
			f.HostOn = false
		}, ItemHostLoop, itemMissing, "operator turned the pursuit loop off", "unset MONOAGENT_PURSUIT_LOOP", "host-off"},
		{"judge is the lead's", func(in *readinessInput, f *missionpursuit.LiveFacts) { f.PinWhy = "the judge's model is the lead's" }, ItemJudgePin, itemMissing, "is the lead's", "other than the lead's", "judge-pin"},
		{"judge unknown while the host is off", func(in *readinessInput, f *missionpursuit.LiveFacts) { f.HostOn = false }, ItemJudgePin, itemMissing, "until the host loop is on", "host_loop", "host-off"},
		{"no goal", func(in *readinessInput, f *missionpursuit.LiveFacts) {
			in.View.GoalFound, in.View.Goal = false, missionpursuit.Goal{}
		}, ItemGoal, itemMissing, "no goal yet", "mission_goal_propose", "no-rubric"},
		{"goal without a rubric", func(in *readinessInput, f *missionpursuit.LiveFacts) {
			in.View.Goal.Criteria = []missionpursuit.StoredCriterion{cmdCrit}
			f.CheckerSetUp = true
		}, ItemGoal, itemMissing, "no rubric criterion", "goal propose 7 --criteria", "no-rubric"},
		{"command checks and no checker", func(in *readinessInput, f *missionpursuit.LiveFacts) {
			in.View.Goal.Criteria = append(in.View.Goal.Criteria, cmdCrit)
			in.Host.VerifierReason = "no scratch folder"
		}, ItemChecker, itemMissing, "no scratch folder", "MONOAGENT_PURSUIT_VERIFIER", ""},
		{"command checks and a checker", func(in *readinessInput, f *missionpursuit.LiveFacts) {
			in.View.Goal.Criteria = append(in.View.Goal.Criteria, cmdCrit)
			f.CheckerSetUp = true
		}, ItemChecker, itemOK, "goal checker", "", ""},
		{"rubric only needs no checker", nil, ItemChecker, itemOK, "no command checks", "", ""},
		{"budget unknown", func(in *readinessInput, f *missionpursuit.LiveFacts) { f.BudgetKnown = false }, ItemMissionBudget, itemMissing, "no known budget", "task session budget 7 --usd", "budget-unknown"},
		{"lead uncapped", func(in *readinessInput, f *missionpursuit.LiveFacts) { f.LeadCapped = false }, ItemLeadCap, itemMissing, "no spend cap", "coder sessions settings set chat1 --budget-usd", "lead-uncapped"},
		{"no chat", func(in *readinessInput, f *missionpursuit.LiveFacts) { in.View.Chat = "" }, ItemChat, itemMissing, "no chat", "mission chat", "no-chat"},
		{"consent pending", nil, ItemConsent, itemMissing, "yours alone", "pursuit preview 7", ""},
		{"away limits are always shown", nil, ItemAwayLimits, itemOK, "3 parked question(s), 20%", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			doc := buildReadiness(readyInput(tc.mut))
			it := itemOf(t, doc, tc.item)
			if it.Status != tc.status || !strings.Contains(it.Detail, tc.detail) || !strings.Contains(it.Fix, tc.fix) || (tc.status == itemOK && it.Fix != "") {
				t.Errorf("%s = %+v, want status %s, detail with %q, fix with %q", tc.item, it, tc.status, tc.detail, tc.fix)
			}
			if tc.blocker != "" && !hasBlocker(doc.Blockers, tc.blocker) {
				t.Errorf("blockers %v lack %s", doc.Blockers, tc.blocker)
			}
		})
	}
}

// ready means every item but the person's consent is ok, and every missing item names a fix: the checklist is never a dead end.
func TestReadinessReadyAndNoMissingItemWithoutAFix(t *testing.T) {
	t.Parallel()
	if d := buildReadiness(readyInput(nil)); !d.Ready || len(d.Blockers) != 0 {
		t.Errorf("a complete world: ready %v blockers %v", d.Ready, d.Blockers)
	}
	d := buildReadiness(readyInput(func(in *readinessInput, f *missionpursuit.LiveFacts) {
		in.HostAlive, f.HostOn, f.BudgetKnown, f.LeadCapped, in.View.GoalFound, in.View.Goal = false, false, false, false, false, missionpursuit.Goal{}
		in.View.Chat = ""
	}))
	if d.Ready {
		t.Error("a world that lacks everything is ready")
	}
	for _, it := range d.Items {
		if it.Status == itemMissing && it.Fix == "" {
			t.Errorf("%s is missing and names no fix", it.ID)
		}
	}
}

// #1766: a host idle only for want of a judge model is one missing thing, so the
// host_loop item names judge_pin as the line that covers it. A host that is
// missing for any other reason is its own line.
func TestReadinessHostIdleForWantOfAJudgeIsCoveredByTheJudgeItem(t *testing.T) {
	t.Parallel()
	idle := buildReadiness(readyInput(func(in *readinessInput, f *missionpursuit.LiveFacts) {
		in.Host = coderhost.PursuitHostInfo{Missing: coderhost.PursuitMissingJudgePin}
		f.HostOn = false
	}))
	if it := itemOf(t, idle, ItemHostLoop); it.CoveredBy != ItemJudgePin || it.Status != itemMissing || it.Fix == "" {
		t.Errorf("idle host: %+v", it)
	}
	if it := itemOf(t, idle, ItemJudgePin); it.CoveredBy != "" {
		t.Errorf("the judge item covers itself: %+v", it)
	}
	for name, mut := range map[string]func(*readinessInput, *missionpursuit.LiveFacts){
		"all set":          nil,
		"host not running": func(in *readinessInput, f *missionpursuit.LiveFacts) { in.HostAlive, f.HostOn = false, false },
		"operator off": func(in *readinessInput, f *missionpursuit.LiveFacts) {
			in.Host = coderhost.PursuitHostInfo{OperatorOff: true, OffSource: "saved", Reason: "turned off"}
			f.HostOn = false
		},
		"judge is the lead's": func(in *readinessInput, f *missionpursuit.LiveFacts) { f.PinWhy = "the judge's model is the lead's" },
	} {
		for _, it := range buildReadiness(readyInput(mut)).Items {
			if it.CoveredBy != "" {
				t.Errorf("%s: %s is covered by %s", name, it.ID, it.CoveredBy)
			}
		}
	}
}

// A begun pursuit reports its state, why it waits and who acts from the same functions as `pursuit status`.
func TestReadinessOfABegunPursuitCarriesItsWaitingReason(t *testing.T) {
	t.Parallel()
	in := readyInput(nil)
	in.View.Pursuit = &missionpursuit.Pursuit{LockedBy: "you", ParkedMax: 3, Pct: 20, WakesMax: 6}
	in.Progress = missionpursuit.Progress{Seen: true, Waiting: "spend"}
	d := buildReadiness(in)
	if p := d.Pursuit; !p.Started || p.State != "waiting" || p.Needs != "you" || p.Waiting != "spend" || p.Next != missionpursuit.NextLine(false, "spend", true, true) {
		t.Errorf("pursuit block = %+v", p)
	}
	if it := itemOf(t, d, ItemConsent); it.Status != itemOK || !d.Ready {
		t.Errorf("consent of a begun pursuit: %+v ready %v", it, d.Ready)
	}
	if buildReadiness(readyInput(nil)).Pursuit.Started {
		t.Error("a pursuit that did not begin is reported as started")
	}
}

// An agent may run this verb, so a fix that names a command only the operator may run is phrased as an ask (the caller is not
// distinguished: the same words serve both). The command text stays whole inside the sentence.
func TestReadinessFixesNamingOperatorCommandsAreAsks(t *testing.T) {
	t.Parallel()
	d := buildReadiness(readyInput(func(in *readinessInput, f *missionpursuit.LiveFacts) {
		in.HostAlive, f.HostOn, f.BudgetKnown, f.LeadCapped = false, false, false, false
		in.View.Goal.Criteria = append(in.View.Goal.Criteria, missionpursuit.StoredCriterion{Criterion: missionpursuit.Criterion{Kind: "command", Spec: "x"}})
	}))
	d2 := buildReadiness(readyInput(func(in *readinessInput, f *missionpursuit.LiveFacts) { f.PinWhy = "the judge's model is the lead's" }))
	d3 := buildReadiness(readyInput(func(in *readinessInput, f *missionpursuit.LiveFacts) { f.HostInvalid = true }))
	operatorOnly := []string{"coder host run", "coder host stop", "task session budget", "coder sessions settings set", "MONOAGENT_PURSUIT_JUDGE", "MONOAGENT_PURSUIT_VERIFIER"}
	n := 0
	for _, doc := range []readinessDoc{d, d2, d3} {
		for _, it := range doc.Items {
			for _, c := range operatorOnly {
				if strings.Contains(it.Fix, c) {
					n++
					if !strings.HasPrefix(it.Fix, "ask the operator to ") {
						t.Errorf("%s fix names %q but is not an ask: %q", it.ID, c, it.Fix)
					}
					break
				}
			}
		}
	}
	if n < 6 {
		t.Errorf("only %d operator-command fixes checked", n)
	}
}

// #1836: a missing item the app can fix itself names that fix as an action id; the others name none.
func TestReadinessItemsNameTheAppsFix(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, item, action string
		mut                func(*readinessInput, *missionpursuit.LiveFacts)
	}{
		{"all set", ItemHostLoop, "", nil},
		{"host not running", ItemHostLoop, FixRestartHost, func(in *readinessInput, f *missionpursuit.LiveFacts) { in.HostAlive, f.HostOn = false, false }},
		{"host info invalid", ItemHostLoop, FixRestartHost, func(in *readinessInput, f *missionpursuit.LiveFacts) { f.HostInvalid = true }},
		{"idle for want of a judge", ItemHostLoop, FixChooseJudge, func(in *readinessInput, f *missionpursuit.LiveFacts) {
			in.Host = coderhost.PursuitHostInfo{Missing: coderhost.PursuitMissingJudgePin}
			f.HostOn = false
		}},
		{"judge item when idle", ItemJudgePin, FixChooseJudge, func(in *readinessInput, f *missionpursuit.LiveFacts) {
			in.Host = coderhost.PursuitHostInfo{Missing: coderhost.PursuitMissingJudgePin}
			f.HostOn = false
		}},
		{"judge is the lead's", ItemJudgePin, FixChooseJudge, func(in *readinessInput, f *missionpursuit.LiveFacts) { f.PinWhy = "the judge's model is the lead's" }},
		{"turned off by the operator", ItemHostLoop, "", func(in *readinessInput, f *missionpursuit.LiveFacts) {
			in.Host = coderhost.PursuitHostInfo{OperatorOff: true, OffSource: "saved", Reason: "turned off"}
			f.HostOn = false
		}},
		{"lead uncapped", ItemLeadCap, FixSetLeadCap, func(in *readinessInput, f *missionpursuit.LiveFacts) { f.LeadCapped = false }},
		{"lead capped", ItemLeadCap, "", nil},
		{"no budget", ItemMissionBudget, "", func(in *readinessInput, f *missionpursuit.LiveFacts) { f.BudgetKnown = false }},
	}
	for _, c := range cases {
		if got := itemOf(t, buildReadiness(readyInput(c.mut)), c.item).Action; got != c.action {
			t.Errorf("%s: %s action = %q, want %q", c.name, c.item, got, c.action)
		}
	}
}

// #1832: a started pursuit carries its counters and its next step as an id, so the app shows the limits used and never a
// terminal command.
func TestReadinessOfAStartedPursuitCarriesItsCountersAndNextAction(t *testing.T) {
	t.Parallel()
	in := readyInput(func(in *readinessInput, f *missionpursuit.LiveFacts) {
		in.View.Pursuit = &missionpursuit.Pursuit{SessionID: 7, Enabled: true, LockedBy: "user", PausedBy: "user"}
	})
	in.Progress = missionpursuit.Progress{Seen: true, WakesUsed: 2, WakesMax: 6, Parked: 1, ParkedMax: 3, SpentAwayUSD: 1.5, BudgetUSD: 20, PctMax: 20, LastRound: "applied"}
	d := buildReadiness(in)
	p := d.Pursuit
	if p.State != missionpursuit.StatePaused || p.NextAction != missionpursuit.ActionResume || p.Progress == nil || p.Progress.WakesUsed != 2 || p.Progress.LastRound != "applied" {
		t.Fatalf("pursuit block = %+v (progress %+v)", p, p.Progress)
	}
	in.View.Pursuit.PausedBy = ""
	in.Progress.Waiting = "lead-uncapped"
	if p := buildReadiness(in).Pursuit; p.NextAction != missionpursuit.ActionSetLeadCap || p.State != missionpursuit.StateWaiting {
		t.Fatalf("waiting pursuit = %+v", p)
	}
}
