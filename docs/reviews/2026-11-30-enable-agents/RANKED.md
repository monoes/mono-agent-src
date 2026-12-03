# What would enable agents more in mono-agent: merged and ranked (2026-11-30)

## (a) Summary
1. 16 reports merged against snapshot v0.310.0 (`/home/monoes/scratch/wt-enable`): 30 bugs, 15 ranked improvements, the rest as one-liners, 6 build batches.
2. Largest theme: work ends, fails or is handed back, and the parent, lead or sender does not learn why or cannot read the result.
3. Second theme: the data exists (page text, run outputs, connections, knowledge, org state) but the agent has no command or tool for it. Much of this is wiring.
4. Fix first: `person_upsert` blanks fields (B1), a failed turn's prose becomes the task report (B2), parent messages are dropped (B3), single-node tests differ from real runs (B6).
5. All checks are static reading; nothing was built or run. Six report claims are wrong or overstated (end of section b).

Marks: **[C]** checked by me in the snapshot; **[R]** reported only; **[W]** wrong. Paths are relative to the snapshot, `internal/` omitted where clear.
Sources are report name + finding number: ctx, bench, brw, gui, chat, comms, eff, integ, mcp, mem, mis, open, orgs, rel, rt, wf. Repetition suggests value; it is not proof.

## (b) Real bugs (excluding PR #1841 and the #1838 issues)

Data or work lost
- **B1 [C]** `person_upsert` writes empty `full_name`, `category`, `job_title`, `introduction` for any field not sent; an approved person drops back to pending. `ai/chat/monoagent_tools_people.go:209`. comms1. S.
- **B2 [C]** A mission child's report is the last prose of its last turn whatever that turn's status, so a failed turn's text is handed back as the result. `cli/chat/chat_mission_children.go:195`, `dynorg/mission_child.go:301-305`. rel3.
- **B3 [C]** Any queued send with an issuer expires after 15 minutes; a child turn may run 60. `coderhost/store.go:364`. rel6. Same line as #1815 (waiting-for-slot case); #1841 does not change it.
- **B4 [C]** `max_turns` and `tool_round_cap` end as `completed`; the check-in reports `child_finished`. `ai/chatevents/normalize.go:43-46`. chat3, rel4.
- **B5 [C]** Worker reports are cut at 8,000 bytes and the truncated flag is discarded. `dynorg/conductor.go:22`, `conductor_events.go:110,140`. orgs3.
- **B6 [C]** `node run` / `node_run` skip expression, `@secret:` and `@img-` resolution that the engine does, so a passing node can fail in a workflow and the reverse. `cli/node/run.go:351-388`, `mcp/node_run.go:104-113`, `workflow/execution_node.go:213-262`. wf2.
- **B7 [C]** Documents an agent writes are registered but never indexed; `documents index --all` covers captures only. `ai/chat/monoagent_tools_vault.go:205`, `captureindex/captureindex.go:178`. mem2.
- **B8 [C]** An MCP-started run belongs to the MCP process and stops when the client closes it; cancel notifications are ignored. `mcp/engine.go:218-239`, `server_handle.go:44-48`. mcp3.
- **B9 [C]** The scoped chat's `run_workflow` kills runs at 2 minutes and returns no execution id. `ai/chat/monoagent_tools_workflows.go:261,304-313`. chat9.

Broken or half-wired
- **B10 [C]** `browser press` dispatches synthetic key events (Enter, Tab defaults not firing is inferred); `type` on a `<select>` appends characters to its value. `chrome-extension/content.js:452-477,328-333`. brw3, brw4.
- **B11 [C]** An agent's `browser open` loads the page, then reloads it: one-time links are consumed. `browserctl/tabs.go:91-99`. brw9.
- **B12 [C]** "Grant access in the side panel" error names a setting that no longer exists. `chrome-extension/background.js:150-161,836-840`. brw11.
- **B13 [C]** `connect for-node app.*` matches a hard-coded list: returns every connection, or maybe the wrong platform (inferred). `cli/connect/direct.go:156-188`. integ4.
- **B14 [C]** `connect oauth` opens the browser with macOS `open` and prints progress to stdout ahead of JSON. `connections/oauth.go:145-150,402`. integ8.
- **B15 [C]** `needs_write:false` never releases the write lease. `dynorg/conductor_run.go:192-197`, `staff.go:119`. orgs4.
- **B16 [C]** A spawn-capable worker's `org_spawn` says "see org_roster"; it has no `org_roster`. `dynorg/tools.go:88-89,126-136`. orgs11.
- **B17 [C]** Isolated writers (mission default in git) silently ignore `own_session` marks. `dynorg/mission_child.go:90-92`, `cli/chat/chat_mission.go:136-141`. mis4.
- **B18 [C]** `files_changed` records edit-tool calls only; shell changes are missed. `dynorg/conductor_events.go:48-90`. orgs12.
- **B19 [C]** The open-ended boss passes no `task_ids`, so each spawn reads as "small" and is refused once. `coderhost/sessionspawn_store.go:44-46`, `spawnadvice.go`. #1841's own test retries. open2.
- **B20 [C]** The canvas builder's node list has no triggers and no descriptions. `cli/chat/chat_prompts.go:45,218`. ctx8.
- **B21 [C]** `task_get` over MCP drops a session task's artifacts. `mcp/task_read.go:135-141`. mem9.
- **B22 [C]** `documents capture --json` always inlines the screenshot (up to 25 MB base64); no part or range flag. `cli/profile/documents_view.go:112-117`. mem4.
- **B23 [C, effect inferred]** A coder chat whose runtime session is gone has no retry or reset: it always resumes the stored id. `cli/chat/chat_run.go:138`. The API already handles this (`openaiapi/tools_leg.go:186`). chat5, rel11.
- **B24 [C code, reachability inferred]** Stop reasons `timeout`/`cancelled` without an error read as `completed` (no case in `normalize.go`; `agentroster/classify.go:78-83` has one). rel4.

Wrong text that costs agents turns
- **B25 [C]** Prompts name `monoagentcli vault` (no such command) and "queue it with `monoagentcli hil ...`" (no queue verb). `profilectx/profilectx.go:302`, `dynorg/workspace.go:111`. ctx2, mem7.
- **B26 [C]** MCP docs say social nodes are "NOT in the default build". `mcp/docs.go:100-101`. ctx5, mcp9.
- **B27 [C]** AGENTS.md says `waiting_user` is never set; `coderhost/host.go:180` and `parked.go:255` set it. bench12.
- **B28 [C]** `session_spawn` offers `different_access_or_model` and `model`/`runtime`, then refuses any other model or runtime. `mcp/session_tools.go:86,96-99`, `coderhost/children_tree.go:16-23`. bench10, chat11, mis9. (The refusal is deliberate.)
- **B29 [C]** Tool text says "run it with workflow_run" for drafts that cannot run; MCP error gives no next step; `save_image` claims to take a local path and refuses it. `mcp/monoagent_tools.go:89`, `authoring.go:137`, `ai/chat/monoagent_tools_defs.go:74-76`. wf4, mcp8, mem11.
- **B30 [C wording, effect inferred]** Every runtime is told its read tool "shows you images". `cli/chat/chat_attach.go:214`. chat7.

Report claims that are wrong or overstated
- **[W]** comms3 "no message row is written": every queued send gets a `pending_approval` history row (`hilsend/comms.go:11`, `store.go:83`). The non-zero exit is real but intentional (`cli/people/messages_compose.go:418-426`).
- **[W, part]** comms2 "cannot tell approved, sent, failed or rejected apart": MCP `message_list` returns `status` and `hil_ref`. Still missing: get by id, reason, notice to the preparer.
- **[W, minor]** ctx3 "no entry for `secret`": `secret agent-access` has one. orgs7 "blocks for the whole run": help says it may hand off to a live serve daemon. ctx1: `workflow validate` is reachable through the chat's Bash scope, though the prompt does not say so. gui4 "no read command syncs lazily": `documents list` syncs browser captures (not folder files).

## (c) Top 15 improvements (value for agents against effort)

**1. Say why a turn or child ended, then continue it** (S for reasons, M for continuation) [C]
- Today: parents see one status word; failed children are all `no_finish`; nothing resumes work cut by limit, error or restart. Own dropped messages are invisible.
- Change: `lastTurnCode`, cut flag, spend in `ChildStatus` and digest; failure cause on child end; one bounded host-made continuation turn (owner decision O1). Fixes B2-B4.
- Evidence: `coderhost/children_control.go:91-108`, `missionchild.go:156-168`, `checkin.go:76`. Sources rel1,3,4,5,7; chat3; open7. Near #1826, #1817.

**2. Let agents read a real page and address what they see** (S read, M observe) [C]
- Today: on non-local sites `eval` is refused, a11y has no selector or ref, no text/html/attr verb. The agent guesses CSS selectors.
- Change: `browser text|html|attr|count` (extension already answers them); `browser observe` + `--ref` using `jevpick`; richer `wait`, `scroll`, `select`.
- Evidence: `cmd/monoagentcli/browser.go:67-72`, `browser_act.go:175`, `chrome-extension/agent_a11y.js:72-79`, `content.js:71-113`, `jevpick/browser.go:41`. brw1,2,3,5.

**3. Read execution outputs in full, selectively** (S-M) [C]
- Today: any item over 4 KB becomes a stub on CLI, MCP and HTTP; `execution` has no node or failed filter.
- Change: keep a head and keys; `workflow_output`/`--node --item --offset`; `--failed`, `--no-items`, `--status`.
- Evidence: `workflow/redact.go:64,165-186`, `cli/workflowrun/execution.go:61,195`. mcp1, wf7.

**4. Give retries and later workers what earlier ones learned** (S, S-M for notes) [C]
- Today: a retried worker's brief lacks the verifier's failure notes, report and branch; workers share no mission or turn notes.
- Change: "Earlier attempts" section from `failureNotes`; a session notes text (and `org_note`) included in every brief.
- Evidence: `dynorg/mission_brief.go:23-67`, `mission_verify.go:337`. mis1,7; orgs1.

**5. Connections visible to agents** (S-M) [C]
- Today: no MCP connection tools (HTTP routes: reported); `validate` checks only that `credential_id` is filled; the profile block lists social logins only.
- Change: `connection_list|for_node|test|resources`; validate resolves the id and returns candidates; fix B13; add connections to the profile block; `node_list` search and an `app` category.
- Evidence: tool list in `mcp/`, `workflow/validator_schema.go:283`, `profilectx.go:201-215`. integ1,3,4,10; mcp2; ctx4.

**6. Lead sees running workers and whole reports** (S) [C]
- Today: a running worker shows status and files only; reports are asked at 200 words and cut silently; research workers cannot write a file.
- Change: elapsed, cost, last tool, text tail in `WorkerInfo`; `report_truncated` and a report file; queue `org_message` to a running worker (M).
- Evidence: `dynorg/conductor.go:304,471,553`, `prompt.go:90`. mis3; orgs2,3,5.

**7. One true source of agent-facing docs** (S fixes, M source) [C]
- Today: B25-B27; `ref commands` is one unfiltered hand-written dump with groups missing; MCP `docs` is a second copy with fewer topics; workers get command names, the lead gets a recipe.
- Change: index generated from cobra with per-group pages; MCP renders `ref` topics; add hil/secrets/missions pages; give workers the recipe; test every command named in a prompt.
- Evidence: `cli/ref/commands.go:12-39`, `mcp/docs.go`, `dynorg/prompt.go:36-48`. ctx2,3,5,6,9; mcp9; mem7; bench4.

**8. Report problems at write time, and give the chat builder real tools** (S MCP, M chat) [C]
- Today: save/add/update return no validation; the scoped chat has type names only, no schema, validate or connect tool, no run input.
- Change: `issues[]` in every authoring result; `get_node_schema`, `validate_workflow`, connect, `input`/`dry_run`; fix B20.
- Evidence: `mcp/authoring.go:391`, `ai/chat/monoagent_tools_defs.go:31-58`. wf6; ctx1,8.

**9. Test-run a workflow the agent just built** (M, owner decision O2) [C]
- Today: manual runs need `is_active`; agent-written definitions need the person's approval to activate. Build and validate end at "run".
- Change: unarmed test run under the existing unapproved-step restrictions (org tools already pass `AllowInactive`); node test through the engine path (B6); `dry_run` on MCP.
- Evidence: `workflow/engine_run.go:332`, `publish.go:31`, `mcp/grant.go:364`. wf1,2; mcp8.

**10. Parents can wait for and read their children** (M) [C]
- Today: no wait or result tool; status holds no agent text; only unattended masters are woken; the lead prompt never names the session verbs.
- Change: `session_wait`, sealed `session_result`/`session_report`; wake attended masters on child end; a prompt section; CLI `--wait` verbs.
- Evidence: `mcp/session_tools.go:78-127`, `coderhost/children_control.go:91`, `checkin.go:76`. chat1,2; open1; gui3.

**11. Control a run over MCP** (M) [C]
- Today: no cancel, retry, detach, versions, evaluate or convert tool; `workflow_status` cannot wait.
- Change: `workflow_cancel|retry`, `detach` (persist-only, daemon adopts; fixes B8), `wait_seconds`; run browser workflows by daemon hand-off (inferred design).
- Evidence: `mcp/tools_workflow.go:240,394-405`, `mcp/engine.go:320-323`. mcp3,4,5; wf5; chat9.

**12. Close the send and inbox loop** (S-M) [C]
- Today: queued send exits as an error; no `hil_get`/sends tool; `hil_list` is pending only and thin; no reject reason or push to the preparer; `message_list` filters by person and limit only.
- Change: queued = success JSON with `hil_id`; `hil_get|sends`; note on reject; message to the preparing conversation; unread/status/search/since/offset and sender/snippet.
- Evidence: `cli/people/messages_compose.go:418`, `mcp/tools_nodes_hil.go:168`, `monoagent_tools_people.go:293-367`. comms2,3,7; mcp10.

**13. Knowledge that can be read back** (S-M) [C]
- Today: the knowledge graph has one reader (general chat); search hits carry no document id; no document tools over MCP; B7, B22.
- Change: index on save; `memory search` CLI + MCP + prompt line; ids, limit and tag filters; capture `--part`; `document_list|get|save`.
- Evidence: `cli/chat/kgtools.go:37`, `chat_run.go:426`, `monomind/docsync.go:227-231`. mem1,2,4,5,6.

**14. Operate static orgs** (S detach and show, M tools) [C; org memory R]
- Today: MCP designs orgs but cannot run, observe, message or stop them; `org run` has no detach; no `org show`.
- Change: `org run --detach` on existing `OrgRunStart`; `org show`; MCP status/report/logs/questions/answer/send/stop; proxy `org memory search`.
- Evidence: `cli/org/org.go:206-219`, `monomind/org_run.go:107`, `mcp/monoagent_tools.go:286-447`. orgs6,7,8; mcp5; gui2.

**15. Wake agents and reach the person** (M-L, owner decision O3) [C by absence]
- Today: no scheduled session, no trigger on session, task, HIL or inbound message, no one-shot time; a waiting session notifies only inside the app.
- Change: `trigger.event` and one-time `at`; operator-made session schedule; send parked questions through the HIL comms channel.
- Evidence: no `trigger.session|task|hil|message` in `internal/`; `coderhost/parked.go:255` has no sender. bench1,2,3; comms10,11. #1833 covers pursuit only.

## (d) Remaining items (all [R] unless marked; effort S/M/L)
- **Browser:** iframes (L, brw6); agent-started recording (M, brw7); `browser.jev` on an existing tab (S-M, brw8); background tabs (S, brw10); dialog accept/dismiss (S, brw11); hover/back/forward (S, brw3); X and LinkedIn actions (L, brw12).
- **Workflows:** retry from a node, run until a node (L, wf3); expression tester (S, wf8); library in search and MCP (S-M, wf9); leaner `workflow generate` that knows connections (M, wf10); `node set --merge`, `runnable_here`, stale skill text (S, wf11); missing output schemas, about 55 of 191 (M-L, ctx10).
- **MCP/HTTP surface:** tools for tables, library, documents, crawl, versions, import (mcp5); `profile_list` (S, mcp6); hide session/boss tools without a token (S, mcp7); structured errors, `list_changed` (S-M, mcp11); paging and filters on lists (S, mcp10); `task_depend`, `task_session_new`, digest (S, mcp12, mem10); task paging and search (S-M, mem8); HTTP authoring and `node_run` routes or fix docs (M, integ9, bench7); MCP over HTTP (M, bench6); `agent_roster` tool (S, rt12).
- **Integrations:** saved public webhook URL, return webhook URLs, doctor line, tunnel (S-M, integ2); `mcp-server add|list|test` (M, integ5); attach saved MCP servers to org roles and coder turns (M + monomind, integ6); OpenAPI importer over MCP (S, integ7); web search/fetch node (S-M, bench11).
- **Comms:** compose/reply tool beyond Outlook (M, comms4); inbox fill from Gmail/IMAP/Telegram, today only `people.sync_outlook_message` writes inbound [C] (M, comms5); read social DMs, per-person replies (M-L, comms6); CRM tags/notes/history/review tools (M, comms8); social lists and templates write tools (S, comms9); `person_ask` (S-M, comms12).
- **Knowledge:** outcome records and agent notes after tasks and sessions (M-L, mem3); `capture add --url --file` (M, mem12); `documents list` syncs captures only [C], folder files need `documents sync` or the app watcher (S-M, gui4); session distill/analyze (M, bench5).
- **Coder chat:** attachments on scoped turns, spawn, send, `org_spawn` (S-M, chat6); image/file chat block (M, chat8); `task_complete` tool for confined turns (M, chat10); compaction or summary restart for non-claude, and after failed turns [C claude-only] (M, chat4, rel10, eff4, rt12).
- **Reliability:** retry launch when admission passes 20 s (S, rel8); in-turn worker retry for timeout and runner error (S-M, rel9); restart tells the agent its tools return next turn (S, rel7).
- **Orgs:** `ask_lead` / lead `org_answer` (M, orgs2, mis2); take browser lease on first use, skip write lease for app roles (M, orgs4); reuse reports across conversations (M, orgs9); parallel, cached staffing (S-M, orgs10); report unloadable or cut skill text (S, ctx11); org designer CLI verbs for sections, schedule, roles (M, gui1).
- **Missions:** mission default concurrency above 3 [C] (S, mis5); rewire dependencies, files, executor (M, mis6); structured hand-back and task proposals (M, mis8); filtered status and report (S, mis10); skip re-staffing unstartable tasks (S, mis11); host starts plan reviewer, fix stale prompt lines (S, mis12; near #1827).
- **Open-ended:** direction worktrees and boss merge (L, open3); boss overview tool (M, open5; near #1837); charter terms every turn (S, open6); boss closes finished child to free budget (S-M, open8; check #1815 first); boss-worded spawn texts (S, open9; near #1812).
- **Speed and cost:** freeze the profile block per conversation, rebuild is per turn [C], cache loss inferred (S-M, eff1); lean worker setup (M, eff2); disk cache of monomind handshake and scan (S, eff3); `agent.ask` concurrency default and batching (S/M, eff6).
- **Runtimes and API:** `--max-tool-rounds`, later native tools by MCP (S/L, rt1); image input on `/v1` and `agent.ask` [C absent] (S-M, rt2, rt4, bench8); keep tool-call leg alive (L, rt3); `json_schema`, `/v1/responses`, embeddings (S-M, rt6); live model lists and `agent models` (M, rt7, gui5); spend estimates (S/M, rt8); stream whole messages (S, rt9).
- **App:** write the app log to a file with a read command (S, gui6).
- **monomind repo:** transient error class and retry time (rel2); native images/PDFs per runtime (chat7, rt10); Gemini CLI runner (rt5); noisy duplicate hooks (S, eff7); mid-run steering (mis3, unverified); typed lost-session error (chat5).
- **Already filed, not repeated:** #1744 (cumulative cost), #1827, #1828, #1837.

## (e) Build batches (one owner per file set)
Shared by all: `CHANGELOG.md`, `AGENTS.md` (both in #1841). `mcp/tools.go` belongs to batch 2; others add tools in new files and register with one line. Overlap with #1841 compared by file name only.

| Batch | Items | Files owned | Overlap with #1841 |
|---|---|---|---|
| 1 Browser | top 2; B10-B12; browser rest | `cmd/monoagentcli/browser*`, `browserctl`, `jevpick`, `nodes/browserjev`, `chrome-extension`, `cli/ref/browser.go` | none |
| 2 Workflows, runs, connections | top 3, 5, 8 (MCP), 9, 11; B6, B8, B13, B14, B29 (MCP workflow text) | `mcp/{tools,tools_workflow,authoring*,generate_tool,node_run,engine,server_handle}.go`, `httpapi`, new `mcp/connection_*`, `workflow`, `cli/{workflowrun,node,connect}`, `connections` | none |
| 3 People, knowledge, scoped chat | top 8 (chat), 12, 13; B1, B7, B9, B21, B22, B29 (`save_image`) | `ai/chat/*`, `mcp/{monoagent_tools,tools_nodes_hil,task_*}.go`, `hilsend`, `cli/people`, `cli/profile/documents*`, `captureindex`, `monomind/docsync.go` | none |
| 4 Agent text and docs | top 7; B20, B25-B27, B30 | `profilectx`, `dynorg/workspace.go`, `mcp/docs.go`, `cli/ref` (other pages), `cli/chat/{chat_prompts,coder_monoagent,chat_attach}.go`, `data/skills` | `AGENTS.md`, `cli/ref/tasks.go`, `ref/catalog/commands_tasks_session.go` |
| 5 Coder sessions and host (after #1841) | top 1, 10, 15; B2-B4, B19, B23, B24, B28 | `coderhost`, `mcp/session_tools.go`, `ai/chatevents`, `cli/chat/{chat_run,chat_coder*,chat_mission_children,coder_sessions*}.go` | heavy: `coderhost/{checkin*,host,store,children,sessionspawn,parked*}.go`, `coder_sessions.go` |
| 6 Dynamic and static orgs, missions (after #1841) | top 4, 6, 14; B5, B15-B18, B28 (mission tool) | `dynorg` (not `workspace.go`), `cli/org`, `monomind/org*.go`, new `mcp/org_run_*` | heavy: `dynorg/{tools,conductor_run,ask,mission_sched,mission_tools_plan,mission_final,mission_verify}.go` |

Batches 1-3 can start now; 4 mostly can. Batch 2 hands `node_list` search to batch 3 (same file as the HIL list); batch 3 takes the `workflow_create` text in `monoagent_tools.go`. Cross-batch pieces: `profilectx` lines for top 5 and 13 go to batch 4; the worker prompt and recipe (top 6, 7) to batch 6; the send-outcome message to a conversation (top 12) and any new trigger (top 15, touches `workflow`) follow batches 5 and 2.

## (f) Needs an owner decision
- **O1** Host-made continuation turns spend money unattended; proposed to count within the existing check-in limit (top 1).
- **O2** Unarmed test run of an unapproved workflow: it sits next to the approval gate (top 9).
- **O3** Session schedules, event triggers and outbound "reach me" messages (top 15).
- **O4** Child sessions on another model or runtime, today deliberately refused (bench10, chat11, mis9, open4). If it stays, only fix the text (B28).
- **O5** A folder and access level for `agent.ask` in approved workflows (bench9).
- **O6** Isolated writers by default outside missions; and own sessions for isolated writers (eff5, mis4, L). Check #1823 and #1824 first.
- **O7** Mission concurrency default: which number (mis5).
- **O8** One-shot decisions through direct provider APIs instead of the monomind runner (eff8).
- **O9** Profile block in the scoped chat: omission may be deliberate (ctx7).
- **O10** Browser tools or daemon hand-off over MCP: the server "never launches Chrome" (mcp4, brw).
- **O11** Saved default runtime when `chat` has no `--runtime`; strictness may be intended (rt11).
- **O12** Boss may close finished children, today operator only (open8).
