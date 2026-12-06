# Comms: what would enable agents more

Agents can read the People inbox and queue sends, but the tool surface is a thin slice of what the CLI and the app do: 4 people tools, 2 message tools and 3 HIL tools against about 60 CLI commands.
The biggest gaps are the loop after a send is queued (the agent never learns the outcome), reading and answering anything that is not Outlook mail, and having no event or one-shot time to wake on.
One finding is a data-loss bug an agent hits on an ordinary call: `person_upsert` blanks the fields it was not given.

Snapshot: `/home/monoes/scratch/wt-enable` (v0.310.0). Paths below are relative to it. Nothing was run; every "verified" is a code read.

## Findings, ranked

### 1. `person_upsert` wipes the fields the call leaves out (bug)
- Today: an agent that updates one field of an existing person (say `job_title`) blanks `full_name`, `introduction` (the drafted DM) and `category` (the review state). On an approved person the empty introduction counts as a change, so the person silently goes back to pending.
- Evidence: `internal/ai/chat/monoagent_tools_people.go:208-210` (`UPDATE people SET full_name = ?, category = ?, job_title = ?, introduction = ?` with the raw args); `internal/peoplereview/peoplereview.go:254-263` (returns the empty category when none was named). MCP `person_upsert` is the same code (`internal/mcp/monoagent_tools.go:234-246`).
- Change: patch semantics, only columns the call names are written. Add the columns the tool cannot set at all: `contact_details`, `website`, `headline`, `location`, `about`.
- Effort S. Verified in code. No issue found.

### 2. An agent never learns what happened to a send it queued
- Today: a queued send returns a HIL id and then nothing. MCP has only `hil_list`, which shows pending items; no tool reads one item by id or lists decided ones, so an MCP-only agent cannot tell approved, edited, sent, failed or rejected apart. Nothing tells the preparing session when the person decides, and a rejection carries no reason, so the agent cannot revise.
- Evidence: MCP HIL tools are `hil_list|hil_approve|hil_reject` only (`internal/mcp/tools.go:219-248`); `toolHilList` selects `status = 'pending'` and drops `kind`, `send`, `digest` and the person link the CLI returns (`internal/mcp/tools_nodes_hil.go:174-199` vs `internal/cli/hil/hil.go:43-77`). The CLI has `hil show <id>` and `hil sends --state` (`internal/cli/hil/send.go:178-237`). `hilsend.Payload` has `Error`, `Result`, `ResolvedAt` but no reason field (`internal/hilsend/types.go:51-97`); `internal/hilsend/resolve.go` references no session or conversation.
- Change: MCP `hil_get` and `hil_sends` (state filter, `preparedBy` filter); bring `hil_list` to the CLI's shape; an optional note on reject and edit, stored on the item; on resolve, queue a host-made message to `preparedBy.conversationId` with the outcome, the final text and the note.
- Effort M. Tool gap verified; "nothing notifies the session" is inferred from `resolve.go` and a grep of `hilsend`, `cli/hil`, `commsync`.

### 3. "Queued for approval" is reported as a failure
- Today: `people messages compose|reply` from an agent exits non-zero with `prepared but NOT sent: ... (item <id>)`. With `--json` there is no document, the HIL id is only inside the error text, and no message row is written, so the person's history does not show the pending draft. An agent reads a normal outcome as an error.
- Evidence: `internal/cli/people/messages_compose.go:418-427` (returns `fmt.Errorf`), and the callers return before `UpsertPersonMessage` (`:95-98`, `:182-185`, `:302-305`).
- Change: exit 0 with `{"queued":true,"hil_id":...,"state":"pending"}` and write the history row with status `pending_approval` and `hil_ref` (the status and column already exist: `messages.go:56`, `monoagent_tools_people.go:289`).
- Effort S. Verified in code.

### 4. No tool drafts or replies to a message; the CLI path is Outlook only
- Today: neither the chat tools nor MCP can compose or reply. An MCP agent must author a workflow or call `node_run` with a hand-built config to answer one email. The CLI commands exist but are hard-wired to `service.outlook_mail`, so Gmail, IMAP/SMTP, Telegram, Slack and social DMs have no "reply to this person" path at all.
- Evidence: no compose tool in `internal/ai/chat/monoagent_tools.go:387-453` or `internal/mcp/monoagent_tools.go`; `runOutlookNode` fetches `service.outlook_mail` only (`messages_compose.go:382-390`), and a reply needs an Outlook `ExternalID` (`:71-73`, `:277-279`).
- Change: one `message_compose` / `message_reply` tool (MCP and chat) that picks the node from the message's `source` and the person's platform (gmail, email_send, telegram, the `*.send_dms` nodes) and goes through the same approval guard.
- Effort M. Verified in code.

### 5. The inbox only fills from Outlook
- Today: `people.sync_outlook_message` is the only node that writes inbound messages to `person_messages`. Mail read with `service.gmail` or `comm.email_read`, and Telegram, Slack or Discord messages, never reach the People inbox, so `message_list` and the unread and intent features see nothing from them. An agent's workaround is one `people messages add` shell call per message.
- Evidence: `internal/nodes/people/` holds only `save.go` and `sync_outlook_message.go`; the sync node reads Graph field names (`sync_outlook_message.go:56-66`).
- Change: a source-neutral `people.sync_message` node (sender, subject, body, sent_at, external_id, source, attachments) plus field mappings for gmail, IMAP and telegram; keep the Outlook node as a preset.
- Effort M. Verified in code.

### 6. Social DMs cannot be read, and replies are one fixed text for everyone
- Today: an agent cannot list DM conversations or read a thread on Instagram, LinkedIn, X or TikTok. The only inbound path is `*.auto_reply_dms`, which sends the same `replyText` to every waiting conversation, so no tailored answer is possible.
- Evidence: `list_conversations` exists as a bot method (`internal/bot/linkedin/messaging.go:409`, `internal/bot/x/dm.go:339`, `internal/bot/tiktok/dm.go:262`) and is called only inside the auto-reply action (`automations/linkedin/actions/auto_reply_dms.json:60-89`; same in `automations/x` and `automations/tiktok`). The node catalogue has no list or read DM node (`internal/cli/ref/catalog/nodes_social.go`).
- Change: expose `<platform>.list_conversations` and `<platform>.read_conversation` as read-only nodes that also feed finding 5; let `auto_reply_dms` take a per-item reply (expression) so an `agent.ask` step can write each one.
- Effort M (a thread reader per platform is new bot code: L for all four). Verified in code.

### 7. Message tools are too thin to triage an inbox
- Today: `message_list` filters by person and limit only. No unread, source, status, direction, intent, date or text search, no paging, no sender name, no snippet. `message_get` leaves out the sender, sent time and attachment paths. There is no tool to mark read, classify, or list drafts. An agent pulls 50 rows and calls `message_get` on each.
- Evidence: `internal/ai/chat/monoagent_tools_people.go:293-340` and `:346-367`; the CLI has `--source --status --unread --intent` and `show` with attachments (`internal/cli/people/messages.go:117-120`, `:241`, `:441-444`), `read|unread` (`messages_read.go:15-46`), `classify` (`messages_classify.go:264`), `drafts` (`messages_drafts.go:24`). Even the CLI has no text search or `--since` on the list, and `all` passes offset 0 (`messages.go:67`).
- Change: add those filters plus `search`, `since`, `offset` to the list (store, CLI, tool); return person name, sender, sent_at and a 200-character snippet; add attachments to `message_get`; add `message_mark_read` and `message_classify`.
- Effort S to M. Verified in code.

### 8. People CRM: tags, notes, history and the review queue have no tools
- Today: tags, status notes, the review queue, the interaction log, scraped posts and comments, same-person links, import and dedupe are CLI only. `person_list` cannot filter by tag or review state and has no offset.
- Evidence: MCP people tools are `person_list|get|upsert|delete` (`internal/mcp/monoagent_tools.go:213-257`); CLI: `tag` (`internal/cli/people/tag.go:18-137`), `status` (`status.go:18-99`), `review list` (`review.go:37`), `interactions` and `posts` (`posts.go:56-263`), `links` (`links.go:20-139`), `import`, `dedupe`.
- Change: `person_tag_add|remove`, `person_note_add`, `person_history` (messages, interactions, posts and notes in one call), `person_review_list`, and `tag`, `category`, `offset` filters on `person_list`.
- Effort M. Verified in code.

### 9. Social lists and message templates are list-only for tools, and barely documented
- Today: a tool can list social lists but not read a list's items, create a list or add to one; it can list message templates but not create one. The CLI adds one list item per call, with no bulk add and no remove-item. AGENTS.md gives social lists one line.
- Evidence: `social_list_list` and `template_list` only (`internal/mcp/monoagent_tools.go:260-284`); CLI `list ls|create|show|delete|add-item` (`internal/cli/sociallist/list.go:19-298`), `message-template list|get|create|delete` (`internal/cli/messagetemplate/template.go:40-232`, no update); `AGENTS.md:268`.
- Change: `social_list_get` (items), `social_list_create`, `social_list_add_items` (array, deduplicated), remove-item in CLI and tool; `template_get|create|update`.
- Effort S. Verified in code.

### 10. Nothing can wake an agent on a comms event, or once at a set time
- Today: triggers are cron, webhook, form, chat, SSE, file, queue, org event, and a failed run. There is none for "new inbound message", "HIL item decided", "task changed" or "run finished successfully", so an agent that waits for a reply or an approval has to poll on a cron. `trigger.schedule` is cron only: "run this once tomorrow at 15:00" needs a workflow that deactivates itself. A coder session has no tool to ask to be woken later.
- Evidence: trigger list `internal/cli/node/palette.go:87-96` plus `trigger.org` and the queue triggers (`internal/cli/ref/catalog/nodes_more.go:239`, `internal/nodes/db/triggers.go:22-27`); `trigger.error` fires on FAILED only (`nodes_more.go:207-215`); schedule config is one cron string (`internal/cli/ref/catalog/nodes_core.go:9-20`, `internal/scheduler/scheduler.go:85-105`); session tools have no wake or delay (`internal/mcp/session_tools.go:78-127`).
- Change: `trigger.event` with kinds `message.received`, `hil.resolved`, `task.changed`, `execution.finished`; an `at` (RFC 3339, fires once) on `trigger.schedule`; a `session_wake` tool (`at` or `after`, with a note) that queues a host-made message.
- Effort M to L. Trigger list verified; "no self-wake" verified for the MCP session tools only.

### 11. The person is told only inside the app
- Today: when an agent waits on a person (send approval, question, critical ask) the signal is the app's badge and chime. If the app is closed or the person is away, the agent waits with no way to reach them, although Telegram, Slack, email and Pushover nodes are all present.
- Evidence: the notification code is frontend only (`wails-app/frontend/src/lib/usePendingCount.js`, `lib/personChime.js`, `components/bubbles/useNotifySound.js`); a search of the Go tree for desktop or push notification code found none in the HIL path.
- Change: a per-profile "reach me" setting (a connection plus a destination) that the daemon uses to send a short "N items wait for you" message with a link when an item is created; with finding 10 an agent could build the same as a workflow.
- Effort M. Inferred (searched, not exhaustive). Related: #1833 covers this for mission pursuit only.

### 12. An agent outside a coder session cannot ask the person a question
- Today: a plain MCP client (Claude Code, Codex) can queue a send or use `task_comment`, but has no tool that raises a question to the person and returns the answer. The ask tools are bound to a session's lead (`session_ask_ancestor`, `session_answer`); `core.human_in_loop` needs a workflow around it.
- Evidence: `internal/mcp/ask_ancestor_tool.go:16-31` (lead only, "not_yours" otherwise); no ask tool in `internal/mcp/tools.go:260-272`.
- Change: `person_ask` (question, optional choices, optional wait seconds) that creates an ordinary HIL item of kind "question" and returns the answer or an id to read with `hil_get` (finding 2).
- Effort S to M. Verified in code.

## Blocked by a deliberate limit
- Sends an agent prepares wait for the person; `hil_approve|reject` refuse an agent for send items (`AGENTS.md:4388-4405`).
- `people review approve|reject` and `people messages send-draft|reject-draft` are operator only (`AGENTS.md:734-735`).
- `publication_delete|redact`, `hil edit`, `hil allow` and `hil pending --all` are operator only.
- Tools never set a person's category to approved (`peoplereview.NotOperatorCategory`).

## Not checked
- Nothing was built or run; behaviour is read from code, not observed.
- The HTTP API's comms routes, the org runtime's ask and gate channels (monomind side), and A2UI cards.
- The app's People, Communications and Human in Loop pages, beyond locating the notification code.
- The catalogue app nodes (Slack, Teams, Gmail operations) for read coverage, and `comm.email_read` cursor behaviour.
- Publications in depth: the tools match the CLI, so no gap was looked for.
- Whether any open issue outside the titles of the 50 listed covers these; only #1833 looked related. No finding here belongs to monomind.
