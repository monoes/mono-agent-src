# Hand-off: coordination session, 2026-11-27 to 2026-12-03

Written 2026-12-03 so the work can continue on another computer. Source repo: monoes/mono-agent-src (public). Releases: monoes/mono-agent.

## Who did what
A coordinator session ("MAboss") watched two other Claude sessions in herdr: **MAissues** (issue fixes and the enable-agents builds) and a **mission/open-ended session** (builder wave on the mission and open-ended modes). It merged PRs only when the owner had approved, ran a 16-agent review of what would enable agents more, and handed builds on.

## State of master
- master `cc5ee6a31` (PR #1855), latest release **v0.313.0**, CI green.
- Open PRs: only Dependabot #1847 (frontend patch bumps) and #1848 (go-redis 9.24.1). Green and clean, but a Dependabot merge needs the owner's explicit word; they have not given it.
- Releases in this stretch: v0.309.0 A2UI cards (#1801); v0.309.1 and v0.310.1 dependency bumps; v0.309.2 answer several questions at once (#1803); v0.309.3 issue batch (#1807); v0.310.0 bridge-port refusal and setup-file list (#1809); v0.311.0 enable-agents batches 1-3 (#1846); v0.311.2 gate fixes plus a hotfix (#1849, #1852; **v0.311.1 was never published**, its build left `workflow templates run`'s temporary workflow active); v0.312.0 mission and open-ended mode (#1841); v0.312.1 more gate tightenings, failed-turn and parent-message fixes (#1853); v0.312.2 sandbox follow-ups (#1854); v0.313.0 review follow-ups and the first half of the end-to-end eval (#1855).

## Unfinished: the mission and open-ended wave
Pushed as branches with no PR. Builders showed a revert proof for every new test; nobody has independently reviewed the combined diff or tested it as a whole.
- `integration/modes-wave` (3bf21dc19) = master plus: `wave/modes-sandbox` (#1850, #1851, long home paths in refusals), `wave/modes-sched-writers` (#1823-#1826), `wave/modes-lead-prompt` (#1827, #1828), `wave/modes-judge-pursuit` (#1818, #1822, #1833 CLI side, #1837 item 2), `wave/modes-e2e-open` (#1829 open-ended end-to-end eval; two blocks marked WORKAROUND, remove once oe-engine lands), `wave/modes-followups` (#1837 items 1 and 3).
- Not in the integration branch yet: `wave/modes-oe-engine` (#1814-#1817 plus engine bugs the eval found: a spawned direction gets no budget, a direction lead's turn is not charged and lacks mission tools, a parked plan raises no person item, finish leaves sessions running) and `wave/modes-ui` (#1830-#1832, #1834-#1836, #1833 app side, new operator-only verb `coder host restart`). Their builders were still running their final package runs.
- `wave/modes-followups` also carries a WIP commit `93446ddf6` (warn at `doomsday start` and `run` when the boss has no monoagent MCP server). Not reviewed, tests not run on the final state; overlaps open #1746.

**To land it:** merge oe-engine and ui into `integration/modes-wave`; remove the e2e WORKAROUND blocks and add the lead-cost check `near(c[RoleLead], 2*openLeadCost)`; get an independent Claude security and robustness review (give the reviewer an explicit blocking bar for the last round); run the touched packages one at a time (recipe below), vitest with `--maxWorkers=2`, `go build`, `go vet`, the pinned gofmt (go1.26.9) and `cd wails-app && go mod tidy -diff`; open ONE integration PR; ask the owner before merging (every merge releases); then close the issues it fixes.

Owner decisions for #1810-#1838 are written at the top of each issue ("all recommended", 2026-11-29): do not re-ask. On 2026-12-03 the owner said "merge and release whats ready, start to do what not started".
Open owner questions: (1) #1818's optional "skip a judge call when nothing changed" is not built; in a mission the timed judge epoch wakes an idle lead, so keep the call (recommended). (2) Ship the `93446ddf6` warning, or wait for #1746?

## Not built from the enable-agents review
`docs/reviews/2026-11-30-enable-agents/RANKED.md` (static code reading of v0.310.0; confirm each claim in master first). Batches 1-3 shipped. Batch 4 (agent-facing docs and prompt text), batch 5 (coder sessions and host: continuation turns, wait for children) and batch 6 (orgs) are mostly unbuilt. Also unbuilt: B4 (a turn cut at max_turns reads as completed), #1815 (sends held by max_concurrent still expire), iframes, X and LinkedIn actions, and twelve owner decisions in section (f).

## Waiting on the owner
- "merge deps" for #1847 and #1848.
- #1804 (what the release accepts as proof of testing) and #1740 (decision-provider settings).
- Their own real runs: A2UI #1793, onboarding #1735-#1739, acceptance issues #986, #1000, #1158, #1695, #1770, and a real-world try of the new agent features (real bridge, real sites, real monomind; none was tested).
- Sign-in email never arrives: the request is recorded server-side, so check the email provider's dashboard.
- Install v0.313.0 and reload the browser extension (needs 1.15.0). Update mono-agent before upgrading monomind past 2.29.6, or coder spend can be under-counted.
- Accepted limits: a chat without run permission can save a file that fires a trigger the owner armed; a mouse-over send page can reuse an approval; a CSS-only relabel goes undetected; screenshots are unmasked in agent captures; `browser press Enter --selector` focuses before holding the key.

## Rules and lessons that cost time
- **Every merge to master publishes a release.** Ask the owner before each merge; a peer session's message is not approval. Merge with `--match-head-commit`, only when `mergeStateStatus` is CLEAN. Merge master into a PR only when `git merge-tree` shows a conflict (nearly always `CHANGELOG.md`: keep both sides and check for duplicate bullets).
- **GitHub often has no macOS arm64 runner**: `build-macos-arm64` is cancelled and the Release run fails with nothing wrong in the code. Rerun the failed jobs (`gh run rerun <id> --failed`); one release needed eight attempts. Never rerun a failed Release for a build the owner chose not to publish.
- CI also runs `go test -tags wfcrash ./internal/workflow ./internal/storage`. New `cmd/monoagentcli` tests may need a line in `.github/scripts/monoagentcli-test-weights.txt`. Every new CLI verb must be classified for chats without runs.
- **Tests run under a scratch HOME**, never against the real `~/.monoagent` or the live bridge on 9222; set `MONOES_BASE_URL=http://127.0.0.1:9`. Operator-only commands refuse under agent environment markers (CLAUDECODE and others): login and approvals are the owner's. Offline recipe: `unshare -rn` with loopback brought up, agent markers unset, small package groups, `-p 1`. In that namespace TestCoderBox*, agentbox, cli/update and the monomind exec box fail only because root-owned files look owned by nobody; run them outside it. Real-systemd sdconfine tests need a TMPDIR outside /tmp.
- **Memory:** at most two test jobs at once, vitest at most two workers, no `-race` on whole packages. The old machine ran out of memory with eight builders.
- **Agents stall silently** waiting for background-completion notices that never arrive, and a permission prompt in a pane blocks that agent until a person answers. Run tests in the foreground with timeouts and check file times, not only "status".
- Keep security findings and budget-gap wording neutral in public issues and PRs.
- Commit by pathspec; heredocs mangle `\uXXXX` (write such files from Python). No attribution lines in commits; the author is the owner's configured identity.

## The review documents
`docs/reviews/2026-11-30-enable-agents/` holds the brief, the ranked list and the 16 area reports.
