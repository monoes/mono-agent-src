# Browser: what would enable agents more

Area: `browser` commands, upload, fill, extraction, tabs, recording, side panel, automation packages, social nodes.
Snapshot: `/home/monoes/scratch/wt-enable` (v0.310.0). Paths below are relative to it. Nothing was run; all claims come from reading code.

## Summary

1. On a real (non-local) site an agent can see a page only as an accessibility tree or a screenshot, yet must act with CSS selectors it has no way to discover: `eval` is refused there and no command returns text, HTML, attributes or selectors. This is the largest gap.
2. The extension and `internal/jevpick` already implement most of what is missing (text/html/attribute/scroll/focus, a numbered-element observation, real CDP mouse and key input, dropdown select); the `browser` CLI exposes none of it. Most fixes are wiring, not new machinery.
3. Recording, `browser.jev` and the social packages have agent dead ends: a recording can only be started by a person, `browser.jev` cannot continue on a tab the agent prepared, and X has 7 actions against Instagram's 18.

## Findings (ranked by value)

### 1. No way to get from "what I see" to "what I can click" on a real site
- Today: `browser a11y` returns `{role,name,value,children}` with no selector, node id or ref (`chrome-extension/agent_a11y.js:72-79`). `click`, `type`, `wait`, `upload`, `screenshot --element`, `styles`, `source` all take a CSS selector (`cmd/monoagentcli/browser_act.go:18,67,130`). `eval` is refused on every gated page (`browser_act.go:175-178`), and gated means any allowed non-local page below `full-no-approvals` (`internal/browserctl/policy.go:166-168`). So at `dev`, `ask` and `full` an agent has to guess selectors.
- Proposed: add `browser observe` that prints the page as numbered actionable elements plus text, and let `click`/`type`/`select` accept `--ref <id>`. `jevpick.Browser.Observe` already produces exactly this (`internal/jevpick/browser.go:41-67,125`: `Actions[{id,kind,label,role,current_value,…}]`, `Text`), with a staleness check (`Fresh`, `browser.go:157`) and execution (`Act`, `browser.go:182`). Alternative, smaller: add a unique selector per node to the `a11y` output.
- Effort: M. Verified in code (the gap); the reuse of jevpick under the submit gate is inferred.

### 2. No read commands for page content
- Today: the extension answers `text`, `html`, `attribute`, `property`, `elements`, `has`, `query_count`, `query_text` (`chrome-extension/content.js:71-113,342-371,851-855`; constants in `internal/extension/protocol.go:40-53`), but the `browser` command list has none of them (`cmd/monoagentcli/browser.go:67-72`, `browser_styles.go:21`, `browser_visual.go:22`). With `eval` refused, an agent on a real site cannot read an element's text, an `href`, a table, or count matches. `capture page --formats readable` gives `readable.md` but is not mentioned in `ref browser`, writes to the inbox by default, and takes no part in the per-context tab (`internal/cli/capture/page.go:37-49,115`).
- Proposed: `browser text [<sel>] [--all]`, `browser html <sel> [--outer]`, `browser attr <sel> <name>`, `browser count <sel>`, and a `browser read` that returns readable markdown of the tab. Add them to `ref browser` and `dynorg.BrowserRules`.
- Effort: S. Verified in code.

### 3. Missing basic actions: scroll, hover, select, back/forward, focus, activate tab
- Today: acting commands are click, type, press, wait, upload, fill, eval only (`browser.go:67-72`). The extension already has `scroll`, `scroll_into_view`, `focus` (`content.js:388-405`, `protocol.go:51-57`) and jevpick has `select` and `scroll` action kinds (`internal/jevpick/browser.go:43`). Nothing for hover (menus that open on hover), history back/forward, or bringing a tab to the front. `type` on a `<select>` appends characters to `el.value` (`content.js:328-333`), which does not choose an option.
- Proposed: `browser scroll [--to <sel>|--by N]`, `browser hover <sel>`, `browser select <sel> <option>`, `browser back|forward`, `browser focus <sel>`, `browser activate`.
- Effort: S-M. Verified in code (absence); the `<select>` behaviour is inferred from the code path.

### 4. `press`, `type` and `click` send synthetic events, so native behaviour does not happen
- Today: `browser press` goes to `keyboard_press`, which only dispatches untrusted `KeyboardEvent`s (`browser_act.go:113`, `chrome-extension/background.js:881-889`, `content.js:452-477`). The browser's own default actions do not follow from those: Enter does not submit a form implicitly, Tab does not move focus, arrow keys do not move a native control. The help example is exactly that case: `browser press Enter --selector "input[name=q]"` (`browser_act.go:100`). `click` is `el.click()` plus synthetic mouse events (`content.js:237-264`), which misses handlers that need pointer events or a trusted event. No key combinations (Ctrl+A, Shift+Tab).
- The trusted path exists and is unused by the CLI: `Input.dispatchMouseEvent` in `chrome-extension/page_action_cdp.js:99-102`, CDP typing in `background.js:1201-1280`.
- Proposed: route `press` through `Input.dispatchKeyEvent` (with modifiers), and give `click`/`type` a CDP path used by default or on `--real`. The agent's tabs already hold the debugger for console recording.
- Effort: M. Synthetic path verified in code; the failure modes are inferred from how browsers treat untrusted events.

### 5. `wait` only waits for an element to appear
- Today: `browser wait <selector>` is the single wait (`browser_act.go:127-155`). No wait for text, for an element to disappear, for a URL change, for load or network quiet. After a click that navigates, an agent polls with repeated commands, each a full process start, database open and bridge lookup (`browser.go:91-137`). `wait_load` and `race` exist in the extension (`protocol.go:74-76`).
- Proposed: `browser wait --text T | --gone <sel> | --url <glob> | --load | --idle [ms] | --any <sel>,<sel>`; print what matched.
- Effort: S. Verified in code.

### 6. Iframes are unreachable
- Today: `content.js` runs in the top frame only (`content.js:675` "manifest has no all_frames"; no `all_frames` in `manifest.json`), so click/type/wait/text never see an iframe's elements. `upload` documents the same (`browser_upload.go:26-28`), and `a11y` is "the main frame only" (`agent_a11y.js:11-12`). Embedded forms, payment and consent frames, and embedded editors cannot be driven; the agent gets "Element not found" with no hint that a frame is the reason.
- Proposed: a `--frame <index|url-substring|selector>` flag resolved through `chrome.scripting.executeScript({frameIds})` or CDP per-frame contexts; `browser frames` to list them; say "the page has N iframes" in the not-found error.
- Effort: L. Verified in code.

### 7. An agent cannot start or stop a recording
- Today: recordings are "made with the extension's side panel" (`internal/cli/record/record.go:25-27`). `record_start` requires the side panel's own port and fails without it (`chrome-extension/recorder_wiring.js:199-204`); there is no bridge command for it in `internal/extension/protocol.go:33-94`. So an agent cannot record its own successful run of a flow to turn it into a reusable action, and cannot ask the user to demonstrate a step and capture it (unlike `browser pick`, which exists for one element).
- Proposed: `record start --tab N --goal "…"` / `record stop` over the bridge, with the recording owned by the CLI context instead of a panel port.
- Effort: M. Verified in code.

### 8. `browser.jev` cannot continue on an existing tab
- Today: the node requires `url` and always opens a new tab on it (`internal/nodes/browserjev/schema.go:7`, `node.go:96-98,244`), and closes it at the end unless the gate keeps it (`node.go:248-252`). An agent that has navigated to the right state with `browser` commands (search done, a dialog open, step 3 of a wizard) cannot hand that tab to Jev for the fiddly part, and cannot take over a tab Jev finished on. Output text is capped at 6000 characters (`internal/jevpick/snapshot.js:97`).
- Proposed: optional `tab_id` (use that tab, no navigation) and `keep_tab: true` (return `tab_id` always, as the awaiting-approval path already does at `gate_run.go:252`).
- Effort: S-M. Verified in code.

### 9. `browser open` loads every page twice for an agent
- Today: `OpenTab` creates the tab, waits for the load, turns the console watch on, then reloads (`internal/browserctl/tabs.go:68,91-99`; documented in `browser_tabs.go:138-140`). Every agent-opened page costs two full loads; a page that is not safe to load twice (a one-time link, a result page) is consumed by the first.
- Proposed: create the tab on `about:blank`, attach the watch, then navigate once. `Navigate` already handles a blank tab (`tabs.go:120-145`).
- Effort: M. Double load verified in code; that attaching on a blank tab works is inferred (the extension's origin check at `background.js:192-212` refuses a tab with no web origin and would need an exception).

### 10. New tabs take the user's focus; no background option
- Today: `createTab({url, active = true})` (`chrome-extension/background.js:956-957`) and the CLI sends only `url` (`tabs.go:68`), so each `browser open` makes the new tab the active one in the user's window. Several agents working at once keep switching the visible tab, and any command that falls back to "the active tab" then follows whoever opened last.
- Proposed: agents open with `active:false` by default, `browser open --foreground` to opt in.
- Effort: S. Verified in code; whether screenshots of a background tab are always correct is not checked.

### 11. Stale or opaque errors that stop an agent
- `Site not authorized for "<cmd>" — grant access to this tab's site in the MonoAgent side panel first.` (`background.js:836-840`). Per the comment at `background.js:150-161` there is no per-site grant any more; this now fires only for a tab with no URL yet (still loading). The agent is told to ask for a setting that does not exist. `browserErr` has no case for it (`cmd/monoagentcli/browser.go:266-280`). Proposed: map it to `tab_blank`/"still loading, retry".
- Nothing handles a page's `alert`/`confirm`/`beforeunload` dialog (`Page.javascriptDialogOpening` appears only in the test harness, `chrome-extension/browser_harness.mjs:266`). Inferred: commands time out until a person dismisses it. Proposed: report `dialog_open` with the text, and `browser dialog accept|dismiss`.
- Effort: S each. First verified in code, second inferred.

### 12. Social package coverage is uneven
- Today (`internal/nodes/testdata/browser_node_types_social.golden`): Instagram 18 actions, TikTok 16, LinkedIn 12, X 7, Hacker News 4, Product Hunt 3. X has no like, reply/comment, follow, list a user's posts or list replies; LinkedIn has no connect/follow; Product Hunt and Hacker News have no search. An agent asked to "reply to mentions on X" has no node, and a package that is not built-in is refused to it (see below), so it cannot fill the gap itself.
- Proposed: bring X and LinkedIn to the Instagram set first (list_user_posts, list_post_comments, like, comment/reply, follow).
- Effort: L (per-site selector work). Verified in code (the list); the package sources live on monoes.me and were not read.

## Blocked by a deliberate limit

- `browser eval`, cookies and raw CDP are refused to agents on non-local pages (`browser_act.go:175`, `ref/browser.go:144`); findings 1-3 are the read-only substitutes.
- `browser network` never returns headers or bodies (`browser_inspect.go:151`).
- Default level for coder, org and other agents is `dev`: local pages plus allowed sites (`ref/browser.go:138`).
- A browser action of a package that is not built-in (recorded, local, installed) is refused to agents (`internal/nodes/agent_run_gate.go:24-60`), as are `record analyze|verify|replay|save`, `automation rerecord`, `automation trust`, `automation new --install` (`internal/cli/record/analyze.go:49,163,243`, `internal/cli/automation/new.go:35-39`). An agent can scaffold and write a package but never run or install it.
- Submit, upload and fill on real sites wait for a person (`browser.go:235-243`).

## What I did not check

- Nothing was executed: every behavioural claim marked "inferred" needs a real browser run.
- `browser fill`'s field matching quality, `browser styles|tokens|source|sweep|diff`, and the screenshot path.
- The side panel UI itself, the chat's page actions (`page_action_*.js`) and A2UI cards.
- The official automation packages' contents (published on monoes.me, not in the snapshot) and `automation doctor`.
- The monomind runner's own browse client and whether coder sessions can also use it; no finding here is assigned to monomind.
- MCP: the `monoagent` MCP server exposes no browser tools; agents use the CLI. I did not assess whether MCP tools would save turns.
- PR #1841 and the #1838 issue set were not re-read; none of the above overlaps their titles. No open issue in the list covers these findings.
