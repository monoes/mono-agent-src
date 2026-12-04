package task

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/monoes/mono-agent/internal/coderhost"
	"github.com/monoes/mono-agent/internal/missionpursuit"
	"github.com/monoes/mono-agent/internal/tasks"
)

// The readiness items, in the order they are shown. Each is "ok" or "missing"; a missing one carries the exact fix.
const (
	ItemHostLoop      = "host_loop"
	ItemJudgePin      = "judge_pin"
	ItemGoal          = "goal"
	ItemChecker       = "checker"
	ItemMissionBudget = "mission_budget"
	ItemLeadCap       = "lead_cap"
	ItemChat          = "chat"
	ItemConsent       = "consent"
	ItemAwayLimits    = "away_limits"
)

const (
	itemOK      = "ok"
	itemMissing = "missing"
)

const hostFix = "ask the operator to choose the judge once with `monoagentcli coder host pursuit judge set RUNTIME/MODEL` (a model other than the lead's; or set MONOAGENT_PURSUIT_JUDGE=<runtime/model> in the coder host's environment) and to start the host, e.g. `monoagentcli coder host run`; if a host is running, `monoagentcli coder host stop` first, because the settings are read once at start; if the operator turned the loop off, `monoagentcli coder host pursuit on`"

// judgeSetFix is the fix of a missing judge model: the pursuit loop is on by default and idles until one is chosen.
const judgeSetFix = "ask the operator to choose a judge model other than the lead's with `monoagentcli coder host pursuit judge set RUNTIME/MODEL` (or MONOAGENT_PURSUIT_JUDGE on the host), then restart the coder host"

// readinessItem is one line of the checklist. The JSON keys are stable within PursuitSchemaVersion.
type readinessItem struct {
	ID     string `json:"id"`
	Status string `json:"status"` // ok | missing
	Detail string `json:"detail"`
	Fix    string `json:"fix,omitempty"` // the exact command or setting, only when missing
	// CoveredBy names another missing item with the same cause and fix, so a list of what is missing shows one line.
	CoveredBy string `json:"covered_by,omitempty"`
	// Action is the fix the app can make itself, with the person's confirmation (one of the Fix* values), only when missing.
	Action string `json:"action,omitempty"`
}

// The fixes the app offers beside a missing item (readinessItem.Action). Every other fix is the terminal's.
const (
	FixChooseJudge = "choose_judge" // save a judge model (coder host pursuit judge set), then restart the coder host
	FixRestartHost = "restart_host" // restart the coder host so it reads the saved settings (coder host restart)
	FixSetLeadCap  = "set_lead_cap" // give the lead's chat a spend limit (coder sessions settings set --budget-usd)
)

// readinessPursuit is the pursuit block: only the host-written facts the existing status already reports.
type readinessPursuit struct {
	Started bool   `json:"started"`
	State   string `json:"state,omitempty"`
	Waiting string `json:"waiting,omitempty"`
	Why     string `json:"why,omitempty"`
	Needs   string `json:"needs,omitempty"`
	Next    string `json:"next,omitempty"`
	// NextAction is Next as an id (missionpursuit.NextAction): Next names terminal commands, the app words the id itself.
	NextAction string `json:"next_action,omitempty"`
	// Progress is what the loop last recorded: wake-ups, parked questions and spend since the person last acted against their
	// limits, the last judge round and when it was read (as `pursuit status` shows it).
	Progress *missionpursuit.Progress `json:"progress,omitempty"`
}

// readinessDoc is the `pursuit readiness --json` document.
type readinessDoc struct {
	SchemaVersion int              `json:"schema_version"`
	Profile       tasks.Profile    `json:"profile"`
	SessionID     int64            `json:"session_id"`
	Ready         bool             `json:"ready"` // every item but consent is ok (consent is the operator's act)
	Blockers      []string         `json:"blockers"`
	Items         []readinessItem  `json:"items"`
	Pursuit       readinessPursuit `json:"pursuit"`
}

// readinessInput is everything buildReadiness decides from; the command fills it, a test injects it.
type readinessInput struct {
	Session   int64
	View      missionpursuit.Readiness
	Host      coderhost.PursuitHostInfo
	HostFound bool
	HostAlive bool
	Progress  missionpursuit.Progress
}

// buildReadiness turns the consent blockers (the one source of truth) and the host facts into the checklist. It decides nothing
// itself: an item is missing exactly when its blocker is in the consent block.
func buildReadiness(in readinessInput) readinessDoc {
	c := in.View.Consent
	blocked := func(code string) bool { return hasBlocker(c.Blockers, code) }
	doc := readinessDoc{SchemaVersion: PursuitSchemaVersion, SessionID: in.Session, Blockers: append([]string{}, c.Blockers...)}
	add := func(id string, missing bool, okText, missText, fix string) {
		it := readinessItem{ID: id, Status: itemOK, Detail: okText}
		if missing {
			it = readinessItem{ID: id, Status: itemMissing, Detail: missText, Fix: fix}
		}
		doc.Items = append(doc.Items, it)
	}
	hostOff := blocked(missionpursuit.BlockHostOff)
	invalid := blocked(missionpursuit.BlockHostInfoInvalid)
	fix := hostLoopFix(in)
	if invalid {
		fix = "ask the operator to restart the coder host (`monoagentcli coder host stop`, then start it) with MONOAGENT_PURSUIT_JUDGE=<runtime/model> and MONOAGENT_PURSUIT_WAKE_CAP_USD, if set, in range: what it published is not a value it would have accepted"
	}
	add(ItemHostLoop, hostOff || invalid, "a running coder host has the pursuit loop on", hostLoopWhy(in, invalid), fix)
	doc.Items[len(doc.Items)-1].Action = fixAction(doc.Items[len(doc.Items)-1], hostLoopAction(in, invalid))
	pinMissing := hostOff || blocked(missionpursuit.BlockJudgePin)
	pinText := "the judge model " + c.Facts.JudgePin + " differs from the lead's"
	pinMiss, pinFix := missionpursuit.BlockReasons[missionpursuit.BlockJudgePin], judgeSetFix
	if hostOff && in.HostAlive && in.Host.Missing == coderhost.PursuitMissingJudgePin {
		pinMiss = "no judge model is chosen yet (judge-pin missing)"
	} else if hostOff {
		pinMiss, pinFix = "not known until the host loop is on", "fix host_loop first"
	} else if c.Facts.PinWhy != "" {
		pinMiss = c.Facts.PinWhy
	}
	add(ItemJudgePin, pinMissing, pinText, pinMiss, pinFix)
	if pinFix == judgeSetFix {
		doc.Items[len(doc.Items)-1].Action = fixAction(doc.Items[len(doc.Items)-1], FixChooseJudge)
	}
	// A host idle only for want of a judge model: both items say it, with one fix.
	if host, judge := &doc.Items[len(doc.Items)-2], doc.Items[len(doc.Items)-1]; host.Fix == judgeSetFix && judge.Fix == judgeSetFix {
		host.CoveredBy = judge.ID
	}
	g := in.View.Goal
	goalMiss := "this mission has no goal yet"
	if in.View.GoalFound {
		goalMiss = missionpursuit.BlockReasons[missionpursuit.BlockNoRubric]
	}
	add(ItemGoal, blocked(missionpursuit.BlockNoRubric), fmt.Sprintf("goal %s with %d criteria (hash %.8s)", g.State, len(g.Criteria), g.Hash), goalMiss,
		fmt.Sprintf("ask the lead to propose one (its mission_goal_propose tool), or propose it yourself with at least one rubric criterion: `monoagentcli task session goal propose %d --criteria FILE`", in.Session))
	needsChecker := missionpursuit.NeedsChecker(g.Criteria)
	checkerMiss := "the goal has command checks and no goal checker is set up on the host"
	if in.Host.VerifierReason != "" {
		checkerMiss += ": " + in.Host.VerifierReason
	}
	checkerOK := "the goal has no command checks, so no checker is needed"
	if needsChecker {
		checkerOK = "the host has a goal checker (" + in.Host.VerifierPin + ")"
	}
	add(ItemChecker, needsChecker && !c.Facts.CheckerSetUp, checkerOK, checkerMiss,
		"ask the operator to set MONOAGENT_PURSUIT_VERIFIER=<runtime/model> (a model other than the judge's and the lead's) on the host and restart it (or, instead, re-propose the goal with rubric criteria only)")
	add(ItemMissionBudget, blocked(missionpursuit.BlockBudgetUnknown), "the mission has a known budget", missionpursuit.BlockReasons[missionpursuit.BlockBudgetUnknown],
		fmt.Sprintf("ask the operator to run `monoagentcli task session budget %d --usd N`", in.Session))
	add(ItemLeadCap, blocked(missionpursuit.BlockLeadUncapped), "the lead's chat has a spend cap", missionpursuit.BlockReasons[missionpursuit.BlockLeadUncapped],
		fmt.Sprintf("ask the operator to run `monoagentcli coder sessions settings set %s --budget-usd N`", in.View.Chat))
	if in.View.Chat != "" {
		doc.Items[len(doc.Items)-1].Action = fixAction(doc.Items[len(doc.Items)-1], FixSetLeadCap)
	}
	add(ItemChat, blocked(missionpursuit.BlockNoChat), "the mission has a chat to wake", missionpursuit.BlockReasons[missionpursuit.BlockNoChat],
		"run the work from a mission chat (a mission session with no chat cannot be pursued)")
	started := in.View.Pursuit != nil
	add(ItemConsent, !started, fmt.Sprintf("the pursuit was begun by %s", locker(in.View.Pursuit)), "you have not begun it: the consent (a typed phrase in the app, or the digest of `pursuit preview`) is yours alone",
		fmt.Sprintf("once the items above are ok, run `monoagentcli task session pursuit preview %d`, read it, and begin with the line it prints (`pursuit begin`; an agent is refused)", in.Session))
	lim := in.View.Limits
	doc.Items = append(doc.Items, readinessItem{ID: ItemAwayLimits, Status: itemOK, Fix: "",
		Detail: fmt.Sprintf("while you are away it stops after %d parked question(s), %d%% of the budget spent or %d wake-up(s) of the lead (the host also caps %d wake-ups and %d judge calls an hour); fixed once begun, set at begin with --parked-max, --pct and --wakes-max",
			lim.ParkedMax, lim.Pct, lim.Wakes, missionpursuit.MaxHostWakesPerHour, missionpursuit.MaxHostJudgeCallsPerHour)})
	doc.Ready = true
	for _, it := range doc.Items {
		doc.Ready = doc.Ready && (it.Status == itemOK || it.ID == ItemConsent)
	}
	if started {
		runs := hostRuns(in.Host, in.HostFound, in.HostAlive)
		pu, pr := *in.View.Pursuit, in.Progress
		doc.Pursuit = readinessPursuit{Started: true, State: missionpursuit.StateOf(pu.Paused(), pr.Waiting, runs), Waiting: pr.Waiting, Why: pr.Why,
			Needs: missionpursuit.NeedsOf(pu.Paused(), pr.Waiting, pr.Seen, runs), Next: missionpursuit.NextLine(pu.Paused(), pr.Waiting, pr.Seen, runs),
			NextAction: missionpursuit.NextAction(pu.Paused(), pr.Waiting, pr.Seen, runs), Progress: &pr}
	}
	return doc
}

// fixAction is action for a missing item, "" for one that is ok.
func fixAction(it readinessItem, action string) string {
	if it.Status != itemMissing {
		return ""
	}
	return action
}

// hostLoopAction is the app's fix of a host that does not run the loop: choose a judge when that is all it lacks, restart it
// when none runs or it published values it would not accept. A loop the operator turned off is the terminal's.
func hostLoopAction(in readinessInput, invalid bool) string {
	switch {
	case invalid, !in.HostFound, !in.HostAlive:
		return FixRestartHost
	case in.Host.OperatorOff:
		return ""
	case in.Host.Missing == coderhost.PursuitMissingJudgePin:
		return FixChooseJudge
	}
	return FixRestartHost
}

func locker(p *missionpursuit.Pursuit) string {
	if p == nil {
		return ""
	}
	return p.LockedBy
}

// hostLoopWhy says in words why the host does not run the loop, from the same published facts `pursuit status` reads.
func hostLoopWhy(in readinessInput, invalid bool) string {
	switch {
	case invalid:
		return "the host published a judge model or wake-up cap that is not a usable value"
	case in.Host.Invalid:
		return "the coder host's status file holds values that are not usable (ignored)"
	case !in.HostFound:
		return "no coder host has published its pursuit state (none is running, or it is older than this field)"
	case !in.HostAlive:
		return "the coder host is not running"
	case in.Host.Missing == coderhost.PursuitMissingJudgePin:
		return "the pursuit loop is on by default on the coder host but idle: no judge model is chosen (judge-pin missing)"
	case in.Host.OperatorOff:
		return "the operator turned the pursuit loop off on the coder host: " + in.Host.Reason
	case in.Host.Reason != "":
		return "the coder host runs with the pursuit loop OFF: " + in.Host.Reason
	}
	return "the coder host runs with the pursuit loop OFF (it started before the loop was on by default, or without a judge model)"
}

// hostLoopFix is the fix of a host that does not run the loop, by the same published facts: the default is ON, so a loop that is
// not running is idle for want of a judge model (judge-pin), turned off by the operator (saved row or environment), or not running.
func hostLoopFix(in readinessInput) string {
	if !in.HostFound || !in.HostAlive {
		return hostFix
	}
	switch {
	case in.Host.OperatorOff && in.Host.OffSource == "env":
		return "ask the operator to unset MONOAGENT_PURSUIT_LOOP (or set it to on) in the coder host's environment and restart the host: the CLI cannot override the environment"
	case in.Host.OperatorOff:
		return "ask the operator to run `monoagentcli coder host pursuit on`, then restart the coder host"
	case in.Host.Missing == coderhost.PursuitMissingJudgePin:
		return judgeSetFix
	}
	return hostFix
}

func writeReadinessText(w io.Writer, p tasks.Profile, doc readinessDoc) {
	printProfileLine(w, p)
	verdict := "NOT ready"
	if doc.Ready {
		verdict = "ready"
	}
	fmt.Fprintf(w, "Pursuit readiness of mission session #%d: %s\n", doc.SessionID, verdict)
	for _, it := range doc.Items {
		fmt.Fprintf(w, "  [%s] %s: %s\n", it.Status, it.ID, it.Detail)
		if it.Fix != "" {
			fmt.Fprintf(w, "      fix: %s\n", it.Fix)
		}
	}
	if pu := doc.Pursuit; pu.Started {
		fmt.Fprintf(w, "  pursuit: %s; needs: %s\n  next: %s\n", pu.State, pu.Needs, pu.Next)
	}
}

func (d Deps) newPursuitReadinessCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "readiness ID",
		Short: "List what is missing for a mission's pursuit to run, each item with its exact fix (read only)",
		Long: `Answers "what is missing for this mission's pursuit to run?". It reads and writes nothing, calls no model and starts nothing; an agent may
run it. Each item is ok or missing, and a missing one carries the exact command or setting that fixes it: the host loop (on by default; idle until a judge is chosen with "coder host pursuit judge set", or off if the operator turned it off, read once at the host's start), the judge's model differing from the lead's, a goal with a rubric
criterion, the goal checker (only when the goal has command checks), the mission's budget, the lead's spend cap, the chat, and your own
consent. The blockers are the ones "pursuit preview" and "pursuit begin" refuse for, from the same function. Once the pursuit has begun
the document also carries its state, why it waits and who has to act, as "pursuit status" does.

--json gives {schema_version, profile, session_id, ready, blockers[], items[{id, status, detail, fix?, covered_by?, action?}], pursuit{started, state?, waiting?, why?, needs?, next?, next_action?, progress?}}.
covered_by names another missing item with the same cause and fix (a host idle only for want of a judge model). action is the fix the
app makes itself with your confirmation: choose_judge, restart_host or set_lead_cap. next_action is next as an id, and progress the
counters "pursuit status" shows (wake-ups, parked questions and spend since you last acted, against their limits).
"ready" is true when every item but consent is ok. Keys are added, never renamed or removed, within one schema_version.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return d.withPursuit(cmd, args, func(ctx context.Context, ps *missionpursuit.Store, p tasks.Profile, session int64) error {
				v, err := ps.Readiness(ctx, p.ID, session, missionpursuit.AwayLimits{}, d.liveFacts(p.ID, session, nil))
				if err != nil {
					return d.beginErr(err)
				}
				host, found, alive := d.hostPursuit()
				in := readinessInput{Session: session, View: v, Host: host, HostFound: found, HostAlive: alive}
				if v.Pursuit != nil {
					if in.Progress, err = ps.GetProgress(ctx, p.ID, session); err != nil {
						return d.taskErr(err)
					}
				}
				doc := buildReadiness(in)
				doc.Profile = p
				if d.JSONOutput() {
					return d.WriteJSON(cmd.OutOrStdout(), doc)
				}
				writeReadinessText(cmd.OutOrStdout(), p, doc)
				return nil
			})
		},
	}
}

// noPursuitErr is the plain-words refusal of a pursuit read for a mission that has no pursuit yet.
func (d Deps) noPursuitErr(err error) error {
	if !errors.Is(err, missionpursuit.ErrNotStarted) {
		return d.taskErr(err)
	}
	return taskCLIError{error: d.NotFound("this mission has no pursuit yet; run `pursuit readiness` to see what is needed"), code: "not_found"}
}
