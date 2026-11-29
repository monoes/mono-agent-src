package catalog

// The task-session entries of `ref commands` (docs/mastermind/plans/2026-10-25-coder-missions-task-sessions.md),
// beside commands_tasks.go's. A session is one goal with its own tasks; the operator opens it.
var taskSessionCommandDocs = []cmdDoc{
	{
		Name:  "task session",
		Short: "Task sessions: one goal with a board of its own, planned as a draft and opened by the operator",
		Usage: "monoagentcli [--profile P] task session new|list|show|rename|tree|plan|approve|pause|resume|stop|archive|budget",
		Flags: `  new      Start a session, as a draft (an agent may; the budget, limits and access level are the operator's)
  list     The profile's sessions
  show     One session: state, limits, progress, goal and history
  rename   Change a session's title (the operator: any; an agent: a draft it started from its own chat)
  tree     The sessions nested below their parents, with state, progress and spend
  plan     Its tasks with their dependencies and acceptance criteria
  approve  Open it: the draft's tasks become Ready (the operator; or the lead of its parent when the operator allows it)
  pause    Stop handing out tasks (the operator or an agent)
  resume   Run a paused session again (the operator only)
  stop     End it and release every claim (the operator or an agent)
  archive  Hide a session that is not running (the operator only)
  budget   Budget, limits, access level, auto-close, spend (the operator only)
  goal     A mission's ultimate goal as typed criteria: an agent proposes, the operator sets or confirms (a changed goal means a new mission)`,
		Examples: []string{
			"monoagentcli --profile work task session list",
			"monoagentcli --profile work task session plan 3",
		},
	},
	{
		Name:  "task session new",
		Short: "Start a session, as a draft: its tasks cannot be taken until the operator approves the plan (an agent may start one; only the operator sets the budget, limits and access level)",
		Usage: "monoagentcli [--profile P] task session new TITLE... [--title TEXT] [--parent ID] [--kind KIND] [--goal TEXT] [--conversation ID] [--client-id KEY] [--budget-usd N] [--max-tasks N] [--max-depth N] [--access LEVEL] [--as NAME]",
		Flags: `  --title string         The title, instead of arguments
  --parent int           Start it below this session (same profile; levels go to 4; its access, budget and caps are the parent's ceiling; an agent: only below a session it works in)
  --kind string          board (default), mission, research, direction or task
  --goal string          What the session is for
  --conversation string  The chat conversation it belongs to
  --client-id string     An idempotency key (up to 64 letters, digits, - or _): a repeat in the profile returns the same session with deduped true, and creates no second one
  --budget-usd float     Budget in dollars (the operator only; 0 for none)
  --max-tasks int        Most tasks it holds (the operator only; default 200)
  --max-depth int        Deepest nesting of tasks (the operator only; default 3)
  --access string        scoped (default), coding, workspace or full: what its workers may do (the operator only)`,
		Examples: []string{`monoagentcli --profile work task session new "Migrate the logger" --goal "one logger everywhere" --as lead-1`},
	},
	{
		Name:  "task session list",
		Short: "The profile's sessions, newest first, with progress and spend",
		Usage: "monoagentcli [--profile P] task session list [--state S] [--all]",
		Flags: `  --state string  Only sessions in this state: draft, running, paused, done, stopped, failed
  --all           Include archived sessions`,
		Examples: []string{"monoagentcli --profile work --json task session list --state running"},
	},
	{
		Name:     "task session show",
		Short:    "One session with its limits, progress, goal and history",
		Usage:    "monoagentcli [--profile P] task session show ID [--events N]",
		Flags:    `  --events int  The newest N events of its history (default 50; 0 for all)`,
		Examples: []string{"monoagentcli --profile work task session show 3"},
	},
	{
		Name:     "task session rename",
		Short:    "Change a session's title, nothing else (the operator renames any session; an agent only a draft it started from its own chat)",
		Usage:    "monoagentcli [--profile P] task session rename ID TITLE... [--as NAME]",
		Examples: []string{`monoagentcli --profile work task session rename 3 "Logger migration"`},
	},
	{
		Name:     "task session tree",
		Short:    "The sessions nested below their parents, ordered by id; --json is an array of root sessions, each with children",
		Usage:    "monoagentcli [--profile P] task session tree [--all]",
		Flags:    `  --all  Include archived sessions`,
		Examples: []string{"monoagentcli --profile work --json task session tree"},
	},
	{
		Name:     "task session plan",
		Short:    "A session's tasks, with what each waits for and how it is judged",
		Usage:    "monoagentcli [--profile P] task session plan ID",
		Examples: []string{"monoagentcli --profile work --json task session plan 3"},
	},
	{
		Name:     "task session approve",
		Short:    "Approve a draft's plan: its tasks become Ready and the session runs (the operator, from their own terminal, not inside a coder turn; or the lead of its parent, identified by its coder-session token, when the operator set agent_approval=lead; giant work waits for the person; an empty draft is refused)",
		Usage:    "monoagentcli [--profile P] task session approve ID [--rev N] [--as NAME]",
		Flags:    "  --rev int   The session revision you read (`rev` in `task session show --json`): refused with code plan_changed if the plan moved since. Optional so scripts keep working; pass it whenever you approve what you read",
		Examples: []string{"monoagentcli --profile work task session approve 3", "monoagentcli --profile work task session approve 3 --rev 12"},
	},
	{
		Name:     "task session person inbox",
		Short:    "The items that wait for you, the person, oldest first; a giant session's plan shows why it is giant work (the operator only)",
		Usage:    "monoagentcli [--profile P] task session person inbox",
		Examples: []string{"monoagentcli --profile work --json task session person inbox"},
	},
	{
		Name:     "task session person full",
		Short:    "The whole plan of one waiting item, no field cut, under the same rev and digest `person inbox` carries; changes nothing (the operator only; needs an open item)",
		Usage:    "monoagentcli [--profile P] task session person full ID",
		Examples: []string{"monoagentcli --profile work --json task session person full 7"},
	},
	{
		Name:     "task session person approve",
		Short:    "Approve the plan of a giant session that waits for you: it runs and the approval is recorded as the person's (the operator only; needs an open item)",
		Usage:    "monoagentcli [--profile P] task session person approve ID --rev N [--digest HASH]",
		Flags:    "  --rev int         The plan revision `person inbox` showed (required): refused if the plan changed since\n  --digest string   The plan digest `person inbox` showed (optional): also refused if the content differs",
		Examples: []string{"monoagentcli --profile work task session person approve 7 --rev 12"},
	},
	{
		Name:     "task session person deny",
		Short:    "Turn a giant plan down: the session stays a draft, the note is kept in its history and sent to its lead (the operator only)",
		Usage:    "monoagentcli [--profile P] task session person deny ID --note TEXT",
		Flags:    "  --note string   Why (required)",
		Examples: []string{`monoagentcli --profile work task session person deny 7 --note "split it in two"`},
	},
	{
		Name:     "task session person ask",
		Short:    "Send a question about a giant plan to its lead as quoted data; the item stays open (the operator only)",
		Usage:    "monoagentcli [--profile P] task session person ask ID --text TEXT",
		Flags:    "  --text string   Your question (required)",
		Examples: []string{`monoagentcli --profile work task session person ask 7 --text "why 30 tasks?"`},
	},
	{
		Name:     "task session person drop",
		Short:    "Approve the lead's proposal to drop a blocked task: it is archived with the reason, what waited on it waits on the replacement (if proposed) or on nothing, and the lead is told (the operator only; needs an open blocked_task item)",
		Usage:    "monoagentcli [--profile P] task session person drop TASK --proposal N",
		Flags:    "  --proposal int   The proposal you read in person inbox (required); the drop is refused if another proposal is open",
		Examples: []string{"monoagentcli --profile work task session person drop 12 --proposal 340"},
	},
	{
		Name:     "task session person keep",
		Short:    "Turn down the lead's proposal to drop a blocked task: it stays blocked, the note is kept in its history and sent to the lead (the operator only)",
		Usage:    "monoagentcli [--profile P] task session person keep TASK --note TEXT",
		Flags:    "  --note string   Why (required): kept in the task's history and sent to the lead",
		Examples: []string{`monoagentcli --profile work task session person keep 12 --note "fix it instead"`},
	},
	{
		Name:     "task session person answer-ask",
		Short:    "Answer a critical ask that a lead raised for you (an ancestor_question item); the answer reaches the asking lead as quoted data and the item closes (the operator only)",
		Usage:    "monoagentcli [--profile P] task session person answer-ask --ask ID --text TEXT",
		Flags:    "  --ask int       The ask id, from the inbox (required)\n  --text string   Your answer (required)",
		Examples: []string{`monoagentcli --profile work task session person answer-ask --ask 4 --text "yes, go ahead"`},
	},
	{
		Name:     "task session pause",
		Short:    "Stop a running session handing out tasks; claims stay (the operator or an agent)",
		Usage:    "monoagentcli [--profile P] task session pause ID [--as NAME]",
		Examples: []string{"monoagentcli --profile work task session pause 3"},
	},
	{
		Name:     "task session resume",
		Short:    "Run a paused session again (the operator only: an agent could undo the operator's pause)",
		Usage:    "monoagentcli [--profile P] task session resume ID",
		Examples: []string{"monoagentcli --profile work task session resume 3"},
	},
	{
		Name:     "task session stop",
		Short:    "End a session for good: every claim is released and its tasks stay where they are (the operator or an agent)",
		Usage:    "monoagentcli [--profile P] task session stop ID [--as NAME]",
		Examples: []string{"monoagentcli --profile work task session stop 3"},
	},
	{
		Name:     "task session close",
		Short:    "End a running or paused session as done and release its claims (the operator only: a mission's lead only proposes the close)",
		Usage:    "monoagentcli [--profile P] task session close ID [--note TEXT]",
		Flags:    "  --note string   Why it is closed (kept in the session's history)",
		Examples: []string{"monoagentcli --profile work task session close 3 --note \"reviewed\""},
	},
	{
		Name:     "task session goal show",
		Short:    "Show the ultimate goal of a mission: its criteria (c1, c2, ...), their state and the hash you confirm",
		Usage:    "monoagentcli [--profile P] task session goal show ID",
		Examples: []string{"monoagentcli --profile work --json task session goal show 3"},
	},
	{
		Name:     "task session goal propose",
		Short:    "Propose the criteria of a mission's ultimate goal (an agent or the operator); it stays a proposal, revisable, until the operator confirms it",
		Usage:    "monoagentcli [--profile P] task session goal propose ID --criteria FILE|-",
		Flags:    "  --criteria string   A JSON array of {\"kind\": command|file|output|rubric, \"spec\", \"expected\"}; at least one rubric; - reads standard input",
		Examples: []string{"echo '[{\"kind\":\"rubric\",\"spec\":\"The report is complete\"}]' | monoagentcli --profile work task session goal propose 3 --criteria - --as lead"},
	},
	{
		Name:     "task session goal set",
		Short:    "Set the criteria of a mission's ultimate goal and confirm them in one step (the operator only). The goal is final: a changed goal means a new mission",
		Usage:    "monoagentcli [--profile P] task session goal set ID --criteria FILE|-",
		Flags:    "  --criteria string   A JSON array of {\"kind\", \"spec\", \"expected\"}; at least one rubric; - reads standard input",
		Examples: []string{"monoagentcli --profile work task session goal set 3 --criteria goal.json"},
	},
	{
		Name:     "task session goal confirm",
		Short:    "Confirm the proposed criteria whose hash you read (the operator only). The goal is final: a changed goal means a new mission",
		Usage:    "monoagentcli [--profile P] task session goal confirm ID --hash HASH",
		Flags:    "  --hash string   The criteria hash printed by goal show; refused if the proposal was revised since",
		Examples: []string{"monoagentcli --profile work task session goal confirm 3 --hash 9f2c..."},
	},
	{
		Name:     "task session goal check",
		Short:    "Show the latest check of a mission's locked goal: what the host measured for each machine criterion, the checker model's verdict, how the commands were contained (UNCONFINED is shown loudly), your rubric criteria in your own words and the dossier hash (read only; an agent sees host facts only, the operator also the cleaned output excerpts)",
		Usage:    "monoagentcli [--profile P] task session goal check ID",
		Examples: []string{"monoagentcli --profile work --json task session goal check 3"},
	},
	{
		Name:     "task session goal answer",
		Short:    "Answer one rubric criterion of a goal check yes or no (the operator only): one call per criterion, refused if the check or the project changed since you read it; the last yes accepts the goal, a no rejects this check and sends your note to the lead",
		Usage:    "monoagentcli [--profile P] task session goal answer ID --check N --criterion cK (--yes | --no) [--note TEXT] --dossier HASH",
		Flags:    "  --check int         The check you read\n  --criterion string  The rubric criterion: c1, c2, ...\n  --yes / --no        Your answer\n  --note string       Your words to the lead (up to 500 bytes)\n  --dossier string    The dossier hash goal check printed",
		Examples: []string{"monoagentcli --profile work task session goal answer 3 --check 2 --criterion c4 --yes --dossier 9f2c..."},
	},
	{
		Name:     "task session pursuit allow-unconfined-checks",
		Short:    "Let goal checks of a mission run its project commands without confinement, or stop that (the operator only; default off): they can then read and write your files, reach local sockets, read /proc, use the keyring and leave processes behind",
		Usage:    "monoagentcli [--profile P] task session pursuit allow-unconfined-checks ID (--on | --off)",
		Examples: []string{"monoagentcli --profile work task session pursuit allow-unconfined-checks 3 --on"},
	},
	{
		Name:     "task session pursuit preview",
		Short:    "Show everything you consent to when a pursuit begins, and write nothing: the goal whole with its hash, the away limits, the dollars table, the host (loop on or off, the judge model, the wake-up cap), the blockers, the chat, the consent digest; --json is what the app's start form is built from (read only; an agent may run it)",
		Usage:    "monoagentcli [--profile P] task session pursuit preview ID [--parked-max N] [--pct N] [--wakes-max N] [--json]",
		Flags:    "  --parked-max int   Stop after this many questions wait for you since you last acted (1 to 20; default 3)\n  --pct int          Stop after this percent of the budget is spent since you last acted (1 to 100; default 20)\n  --wakes-max int    Stop after the pursuit woke the lead this many times since you last acted (1 to 50; default 6)",
		Examples: []string{"monoagentcli --profile work task session pursuit preview 3 --json"},
	},
	{
		Name:     "task session pursuit begin",
		Short:    "Confirm the goal and start the pursuit in one step, for exactly what pursuit preview showed; the goal becomes final (the operator only). Refused, writing nothing, when the goal, the host facts or the chat differ from the preview (stale, consent_stale, chat_mismatch), the pursuit already started, or something blocks it",
		Usage:    "monoagentcli [--profile P] task session pursuit begin ID --goal-hash HEX64 --consent HEX64 --chat CONV [--parked-max N] [--pct N] [--wakes-max N] [--json]",
		Flags:    "  --goal-hash string   The goal's full hash, as pursuit preview showed it\n  --consent string     The consent digest pursuit preview showed\n  --chat string        The mission's chat, as pursuit preview showed it\n  --parked-max int     Stop after this many questions wait for you since you last acted (1 to 20; default 3)\n  --pct int            Stop after this percent of the budget is spent since you last acted (1 to 100; default 20)\n  --wakes-max int      Stop after the pursuit woke the lead this many times since you last acted (1 to 50; default 6)",
		Examples: []string{"monoagentcli --profile work task session pursuit begin 3 --goal-hash 9f2c... --consent 41ab... --chat chat1"},
	},
	{
		Name:     "task session pursuit start",
		Short:    "Start the pursuit of a mission whose goal is confirmed, and lock the goal with it (the operator only)",
		Usage:    "monoagentcli [--profile P] task session pursuit start ID [--parked-max N] [--pct N] [--wakes-max N]",
		Flags:    "  --parked-max int   Stop after this many questions wait for you since you last acted (1 to 20; default 3)\n  --pct int          Stop after this percent of the budget is spent since you last acted (1 to 100; default 20)\n  --wakes-max int    Stop after the pursuit woke the lead this many times since you last acted (1 to 50; default 6)",
		Examples: []string{"monoagentcli --profile work task session pursuit start 3 --parked-max 5"},
	},
	{
		Name:     "task session pursuit pause",
		Short:    "Pause a mission's pursuit: no new work until the operator resumes it (the operator only)",
		Usage:    "monoagentcli [--profile P] task session pursuit pause ID",
		Examples: []string{"monoagentcli --profile work task session pursuit pause 3"},
	},
	{
		Name:     "task session pursuit resume",
		Short:    "Resume a paused pursuit (the operator only)",
		Usage:    "monoagentcli [--profile P] task session pursuit resume ID",
		Examples: []string{"monoagentcli --profile work task session pursuit resume 3"},
	},
	{
		Name:     "task session pursuit status",
		Short:    "Show a mission's pursuit: started by, paused or running, its away limits, how far each has come (wake-ups, parked questions, metered spend, the judge's and the lead's spend, failed judge rounds, the host-wide hourly caps) why it waits for you, and what this host does with it: the host switch (MONOAGENT_PURSUIT_JUDGE, off by default), the judge model and the cap X on one wake-up turn; also the epochs (count, the latest one's trigger and state), the directions by state with their ids, the last judge round, the state and who has to act (needs: you, host or none), a line on what you can do next, and schema_version in --json; direction titles are agent text and sit apart in agent_text; the goal-check line is a stub until a goal checker exists (read only)",
		Usage:    "monoagentcli [--profile P] task session pursuit status ID",
		Examples: []string{"monoagentcli --profile work task session pursuit status 3"},
	},
	{
		Name:     "task session pursuit readiness",
		Short:    "List what is missing for a mission's pursuit to run: the host switch (MONOAGENT_PURSUIT_JUDGE) and the judge's model, a goal with a rubric criterion, the goal checker (only for command checks), the mission's budget, the lead's spend cap, the chat and your own consent; each item is ok or missing with the exact fix; --json carries schema_version, ready, blockers and items (read only, no model call)",
		Usage:    "monoagentcli [--profile P] task session pursuit readiness ID",
		Examples: []string{"monoagentcli --profile work task session pursuit readiness 3 --json"},
	},
	{
		Name:     "task session pursuit list",
		Short:    "List the missions in pursuit for this profile, one row each: session, state (running, paused, waiting or off-host), the waiting code, who has to act (you, host or none) and the title, shown as agent text; --json adds schema_version (read only)",
		Usage:    "monoagentcli [--profile P] task session pursuit list",
		Examples: []string{"monoagentcli --profile work task session pursuit list --json"},
	},
	{
		Name:     "task session retire-worker",
		Short:    "Retire the idle worker of a mission task so the lead cannot message it; the task's evidence is kept (the operator only)",
		Usage:    "monoagentcli [--profile P] task session retire-worker SESSION TASK [--note TEXT]",
		Flags:    "  --note string   Why it is retired (kept in the session's history)",
		Examples: []string{"monoagentcli --profile work task session retire-worker 3 12 --note \"its context is stale\""},
	},
	{
		Name:     "task session archive",
		Short:    "Hide a session that is not running or paused; its tasks stay (the operator only). Refused while draft, running or paused sessions are below it, unless --cascade",
		Usage:    "monoagentcli [--profile P] task session archive ID [--cascade]",
		Flags:    "  --cascade   Also stop (running, paused) and archive every session below it, the deepest first, in one write; prints the archived ids",
		Examples: []string{"monoagentcli --profile work task session archive 3", "monoagentcli --profile work --json task session archive 3 --cascade"},
	},
	{
		Name:  "task session budget",
		Short: "Set a session's budget, limits, access level or auto-close setting, or record spend (the operator only)",
		Usage: "monoagentcli [--profile P] task session budget ID [--usd N] [--max-tasks N] [--max-depth N] [--max-retries N] [--access LEVEL] [--auto-close on|off] [--spend N] [--note TEXT]",
		Flags: `  --usd float        Budget in dollars (0 for none); a session that has spent it hands out no tasks; under a parent with a budget, above 0 and at most the parent's
  --max-tasks int    Most tasks the session holds (the only bound on additions after approval)
  --max-depth int    Deepest nesting of tasks
  --max-retries int  Failed verifications a task may have before it is blocked (default 2)
  --access string    scoped, coding, workspace or full
  --auto-close string  on: a verifier's pass closes the task to Done; off (the default): only the operator closes it
  --spend float      Record this much more spent, in dollars
  --note string      What the spend was for`,
		Examples: []string{"monoagentcli --profile work task session budget 3 --usd 20 --auto-close off"},
	},
	{
		Name:     "task session reservation list",
		Short:    "List the money workers hold out of a session's budget, newest first (read-only; the operator, or an agent for its own session)",
		Usage:    "monoagentcli [--profile P] task session reservation list SESSION [--json]",
		Examples: []string{"monoagentcli --profile work --json task session reservation list 3"},
	},
	{
		Name:  "task session reservation resolve",
		Short: "Say what an expired worker reservation cost: it is charged to the session and its hold is released (the operator only)",
		Usage: "monoagentcli [--profile P] task session reservation resolve ID --usd N [--note TEXT]",
		Flags: `  --usd float    What the reservation cost in total, in dollars, 0 to 1000000000 (not below what it already charged; 0 charges nothing more); required
  --note string  Where the figure comes from (kept on the reservation)`,
		Examples: []string{`monoagentcli --profile work task session reservation resolve 7 --usd 1.25 --note "from the provider bill"`},
	},
	{
		Name:  "task split",
		Short: "Replace a session task that has not begun by two or more; they keep its dependencies and what waited for it waits for all of them (the operator or an agent)",
		Usage: "monoagentcli [--profile P] task split ID --into \"TITLE|ACCEPTANCE\" --into \"TITLE|ACCEPTANCE\"... [--as NAME]",
		Flags: `  --into string  One part, as TITLE|ACCEPTANCE; give it two or more times (at most 20)`,
		Examples: []string{
			`monoagentcli --profile work task split 12 --into "Parse the flag|go test ./cmd -run Flag passes" --into "Use it|the flag changes the output" --as lead-1`,
		},
	},
	{
		Name:  "task verify",
		Short: "A verdict on a session task in Review: --pass marks it verified (closing it stays the operator's unless auto-close is on); --fail sends it back to Ready with the note, up to max retries, then blocks it",
		Usage: "monoagentcli [--profile P] task verify ID (--pass | --fail) [--note TEXT] [--as NAME]",
		Flags: `  --pass         The task meets its acceptance criteria
  --fail         It does not (needs --note)
  --note string  What you checked, or what is wrong`,
		Examples: []string{
			`monoagentcli --profile work task verify 12 --pass --note "go test passes" --as checker-1`,
			`monoagentcli --profile work task verify 12 --fail --note "the flag is ignored" --as checker-1`,
		},
	},
	{
		Name:  "task artifact",
		Short: "Attach evidence to a session task: a commit, a file, a report, test output (the operator, the agent that holds the task, or a verifier of a task in Review)",
		Usage: "monoagentcli [--profile P] task artifact ID --kind KIND --ref REF [--note TEXT] [--as NAME]",
		Flags: `  --kind string  commit, file, report, test, diff, log, url or other
  --ref string   A commit's full object id (git rev-parse HEAD), a path, a URL
  --note string  What it shows`,
		Examples: []string{`monoagentcli --profile work task artifact 12 --kind commit --ref 4f129c2e0f3a9d1b7c5e8a6d2b4f0c9e1a3d5b7f --as worker-1`},
	},
	{
		Name:     "task depend",
		Short:    "Make a session task wait for others, which must be done first; a cycle is refused (the operator or an agent)",
		Usage:    "monoagentcli [--profile P] task depend ID --on ID[,ID...] [--as NAME]",
		Flags:    `  --on string  The ids it must wait for, comma separated`,
		Examples: []string{"monoagentcli --profile work task depend 14 --on 12,13"},
	},
	{
		Name:     "task undepend",
		Short:    "Stop a session task waiting for others (the operator only)",
		Usage:    "monoagentcli [--profile P] task undepend ID DEPENDENCY_ID...",
		Examples: []string{"monoagentcli --profile work task undepend 14 12"},
	},
}
