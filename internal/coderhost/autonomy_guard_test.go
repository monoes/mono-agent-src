package coderhost

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// A static guard: the autonomy, ledger and parked-question sources decide who
// answers and write the answers down. They may queue a note (Enqueue) and move
// questions, decisions and the session's state; they may not name any function
// that confirms a mission, approves a plan or a task session, resolves an HIL
// item, or changes settings, access or budgets. A future change that needs one
// of them has to change this list on purpose.

// approvalWriters are the identifiers that write an approval or widen what a
// session may do. Matching is by name, on every identifier, so a method call, a
// field, a function value and a composite-literal key are all caught.
var approvalWriters = []string{
	// mission confirmation (this package)
	"Confirm", "ConsumeConfirm", "PeekConfirm", "Revoke", "MissionConfirm", "confirmKey",
	"StashMissionToken", "TakeMissionToken", "WantsMission", "wantsMissionMark", "confirmPrefix", "sweepConfirms", "dropConfirm",
	// plan and task-session approval, human-in-the-loop send gates (other packages)
	"Approve", "ApproveSession", "ApprovedBy", "DecideSubmitItem", "DecideSiteItem", "DecideSubmitItemIf", "DecideSiteItemIf", "HoldUpload", "HoldFill", "Hold",
	"Confirmed", "MissionConfig", "MissionAccess",
	// operator-only settings, access and budget raises, tree shape
	"SaveSettings", "UpdateSettings", "SetUnattended", "SetBudget", "carveBudget", "SetRole", "Spawn", "SetChild", "OperatorOnly", "capAccess", "childAccess",
	"SetCommand", // ending or re-marking a command is the host loop's
}

// producer.go and session_answer.go are the model- and master-facing doors to the same backend.
var autonomyFiles = []string{"autonomy*.go", "ledger*.go", "parked*.go", "producer.go", "session_answer.go"}

// tablesAllowed are the only tables these files may name in SQL.
var tablesAllowed = map[string]bool{"coder_session_questions": true, "coder_session_decisions": true, "coder_session_commands": true, "coder_sessions": true, "coder_session_person_items": true}

var (
	sqlTable      = regexp.MustCompile(`(?i)\b(?:FROM|INTO|UPDATE|JOIN)\s+([a-z_][a-z_0-9]*)`)
	sqlCmdWrit    = regexp.MustCompile(`(?i)(?:UPDATE|INSERT\s+(?:OR\s+\w+\s+)?INTO|DELETE\s+FROM)\s+coder_session_commands`)
	sqlSessionNew = regexp.MustCompile(`(?i)INSERT\s+(?:OR\s+\w+\s+)?INTO\s+coder_sessions\b`)
	sqlSession    = regexp.MustCompile(`(?is)UPDATE\s+coder_sessions\s+SET\s+(.*?)(?:\bWHERE\b|$)`)
	sqlAssign     = regexp.MustCompile(`(?i)(?:^|,)\s*([a-z_]+)\s*=`)
	sqlFormat     = regexp.MustCompile(`(?i)\b(?:FROM|INTO|UPDATE|JOIN)\s+%[a-z]`)
)

func nonTestFiles(t *testing.T, patterns ...string) []string {
	t.Helper()
	seen := map[string]bool{}
	var out []string
	for _, p := range patterns {
		m, err := filepath.Glob(p)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range m {
			if !strings.HasSuffix(f, "_test.go") && !seen[f] {
				seen[f] = true
				out = append(out, f)
			}
		}
	}
	sort.Strings(out)
	return out
}

func parse(t *testing.T, file string) *ast.File {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestAutonomySourcesNameNoApprovalWriter(t *testing.T) {
	files := nonTestFiles(t, autonomyFiles...)
	if len(files) < 4 {
		t.Fatalf("the guard sees only %v: it would pass on nothing", files)
	}
	forbidden := map[string]bool{}
	for _, n := range approvalWriters {
		forbidden[n] = true
	}
	for _, file := range files {
		f := parse(t, file)
		inChain := map[*ast.BinaryExpr]bool{}
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			if strings.Contains(p, "mono-agent/internal/") {
				t.Errorf("%s imports %s: these files decide who answers, they use nothing outside the package", file, p)
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.Ident:
				if forbidden[x.Name] {
					t.Errorf("%s: names %s, an approval/settings writer", file, x.Name)
				}
			case *ast.BasicLit:
				if x.Kind == token.STRING {
					v, _ := strconv.Unquote(x.Value)
					checkSQL(t, file, v)
				}
			case *ast.BinaryExpr:
				// "DELE" + "TE FROM configs" must not hide what the pieces say together.
				if x.Op == token.ADD && !inChain[x] {
					var lits []string
					flattenAdd(x, inChain, &lits)
					checkSQL(t, file, strings.Join(lits, ""))
				}
			}
			return true
		})
	}
}

// flattenAdd collects the string literals of a chain of + and marks the chain's nodes.
func flattenAdd(e ast.Expr, seen map[*ast.BinaryExpr]bool, lits *[]string) {
	switch x := e.(type) {
	case *ast.BinaryExpr:
		if x.Op == token.ADD {
			seen[x] = true
			flattenAdd(x.X, seen, lits)
			flattenAdd(x.Y, seen, lits)
		}
	case *ast.ParenExpr:
		flattenAdd(x.X, seen, lits)
	case *ast.BasicLit:
		if x.Kind == token.STRING {
			v, _ := strconv.Unquote(x.Value)
			*lits = append(*lits, v)
		}
	}
}

// checkSQL applies the SQL rules to one piece of text. Limit: text built from a
// variable (not a literal) is not seen; the behavioural matrix test is the backstop.
func checkSQL(t *testing.T, file, s string) {
	t.Helper()
	if looksLikeSQL(s) {
		for _, m := range sqlTable.FindAllStringSubmatch(s, -1) {
			if !tablesAllowed[strings.ToLower(m[1])] {
				t.Errorf("%s: SQL touches %s", file, m[1])
			}
		}
	}
	if sqlCmdWrit.MatchString(s) {
		t.Errorf("%s: writes coder_session_commands directly; queue through Enqueue", file)
	}
	if sqlSessionNew.MatchString(s) {
		t.Errorf("%s: inserts a coder_sessions row; the store creates sessions", file)
	}
	for _, m := range sqlSession.FindAllStringSubmatch(s, -1) {
		for _, a := range sqlAssign.FindAllStringSubmatch(m[1], -1) {
			if a[1] != "state" && a[1] != "updated_at" {
				t.Errorf("%s: updates coder_sessions.%s; only state (and updated_at) are the autonomy paths' to move", file, a[1])
			}
		}
	}
	if looksLikeSQL(s) && sqlFormat.MatchString(s) {
		t.Errorf("%s: SQL built with a format verb in the table position; write the table name out", file)
	}
}

func looksLikeSQL(s string) bool {
	// the SQL in this package is written in capitals; ordinary prose is not
	return strings.Contains(s, "SELECT ") || strings.Contains(s, "UPDATE ") || strings.Contains(s, "INSERT ") || strings.Contains(s, "DELETE ")
}

// Every place in the package that queues a command or settles a question is
// listed. A new one fails here until it is reviewed against the no-approval
// rule and added, with the test above or its own, covering it.
func TestEveryCommandQueueingSiteIsKnown(t *testing.T) {
	want := map[string]int{ // call sites per function
		"pursuit_wake.go:EnqueueWithPursuit":       1, // enqueueOn (in the woken-epoch transaction): the pursuit loop's host-made wake-up (pursuit- turn id, no issuer, no mission marker; it approves nothing), queued once per applied epoch while the person's pursuit runs
		"pursuit_check_wake.go:EnqueueWithAccept":  1, // enqueueOn (in the wake-up count's transaction): the accept wake, a host-made pursuit-accept- turn id (no issuer, no mission marker; it approves nothing), queued once per accepted check after the person's own answers
		"store.go:EnqueueWithCheckin":              1, // enqueueOn (in the check-in's transaction): a host check-in (checkin- turn id, no issuer; it approves nothing), written with its baseline
		"children_control.go:SendToChild":          1, // Enqueue: a master's send (master- turn id, issuer)
		"children_control.go:ControlChild":         1, // Enqueue: pause/resume/stop by a master
		"children.go:spawnWith":                    1, // Enqueue: a master's first message to a new child
		"parked_deliver.go:deliver":                1, // Enqueue: an answer note (answer- turn id)
		"person_deny.go:tellDenied":                1, // Enqueue: the lead told a plan was turned down (answer-p-deny- turn id keyed by item and round, no issuer; it approves nothing)
		"person_plan.go:TellLeadAboutPlan":         1, // Enqueue: the person's own words about a giant plan (answer-p turn id, no issuer; it approves nothing: only the operator's CLI verbs call it)
		"person_blocked.go:tellLeadAboutDropOn":    1, // Enqueue: the person's answer to the lead's proposal to drop a blocked task (answer-p turn id, no issuer; it approves nothing: the drop itself is the tasks store's, and only the operator's CLI verbs call it)
		"ask_ancestor.go:publishAsk":               1, // enqueueOn (in the ask's transaction): a normal ask to an ancestor lead (ask-q- turn id, no issuer, sealed text, no authority)
		"send_bounded.go:EnqueueSendBounded":       1, // enqueueOn (in one write transaction with its bounds): the steer's and the boss first turn's send (t- turn id, no issuer; it approves nothing: the text is wrapped as untrusted steering, and only the user's own CLI verbs call it)
		"store.go:Enqueue":                         1, // enqueueOn: Enqueue is the same insert on the store's own handle
		"ask_reply.go:closeAndDeliver":             1, // enqueueOn (in the answer's transaction): the sealed reply to the asker (ask-r- from an ancestor lead, ask-p- from the person)
		"missionchild.go:queueCascadeStop":         1, // Enqueue: a stop of a mission child whose lead or mission ended (no send, no issuer)
		"sessionspawn.go:SpawnSession":             1, // Enqueue: a lead's first message to the session it spawned (master- turn id, issuer)
		"treecascade.go:queueCascade":              1, // Enqueue: the host's own pause or resume of a descendant of a paused session (no send, no issuer)
		"missionchild.go:reconcileChild":           1, // Enqueue: a pause of a paused mission's child (no send, no issuer); its resume goes through enqueueCascadeResume (store.go), which a person's pause stops
		"mission_continue.go:QueueMissionContinue": 1, // Enqueue: the lead's next turn after the operator's own approve or resume (mission- turn id, no issuer, no mission marker; it approves nothing: the session is already running), as the app starts it
	}
	// Only the parked-question code may deliver an answer, apply a default or write the ledger.
	ownedByParked := map[string]bool{"deliver": true, "applyDefault": true, "Record": true, "redeliver": true}
	got := map[string]int{}
	for _, file := range nonTestFiles(t, "*.go") {
		f := parse(t, file)
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				// every selector, so a method value (f := s.Enqueue) counts as a call
				if sel, ok := n.(*ast.SelectorExpr); ok {
					if sel.Sel.Name == "Enqueue" || sel.Sel.Name == "enqueueOn" {
						got[file+":"+fd.Name.Name]++
					}
					if ownedByParked[sel.Sel.Name] && !strings.HasPrefix(file, "parked") && !strings.HasPrefix(file, "ledger") && file+":"+fd.Name.Name != "producer.go:RecordOwn" && file+":"+fd.Name.Name != "ask_ancestor.go:recordAsk" {
						t.Errorf("%s:%s uses %s, which only the parked-question code may", file, fd.Name.Name, sel.Sel.Name)
					}
				}
				return true
			})
		}
	}
	for k, n := range got {
		if want[k] == 0 {
			t.Errorf("new Enqueue call site %s: review it against the no-approval rule and list it", k)
		} else if n != want[k] {
			t.Errorf("%s has %d Enqueue call sites, the list says %d: review the new one and update the list", k, n, want[k])
		}
	}
	for k := range want {
		if got[k] == 0 {
			t.Errorf("listed call site %s is gone: update the list", k)
		}
	}
}
