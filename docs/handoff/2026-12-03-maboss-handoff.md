# Hand-off: MAboss coordination session (2026-11-27 to 2026-12-03)

Written 2026-12-03 evening so the work can continue on another machine. Repo: monoes/mono-agent-src (source, public), releases in monoes/mono-agent.

## What this session did
It was the coordinator ("MAboss") over two other Claude sessions in herdr: MAissues (issue fixes and enable-agents builds) and a mission-mode session. It checked them hourly, merged PRs the owner approved, ran a 16-agent review of what would enable agents more, and handed builds on. Neither of those sessions is running any more; their unpushed work is on local branches listed below.

## State when this was written
- master `cc5ee6a31` (PR #1855), latest release **v0.313.0**, master CI green.
- Open PRs: only Dependabot #1847 (frontend patch bumps) and #1848 (`go-redis` 9.24.1). Both green and clean. **The owner has not said "merge deps"; a Dependabot merge needs their explicit word.**
- Releases shipped in this stretch: v0.309.0 A2UI cards (#1801), v0.309.1 and v0.310.1 dependency updates (#1802, #1842), v0.309.2 several-questions-at-once (#1803), v0.309.3 issue batch (#1807), v0.310.0 bridge-port refusal and setup-file list (#1809), v0.311.0 enable-agents batches 1-3 (#1846), v0.311.2 gate fixes plus template-run hotfix (#1849, #1852; **v0.311.1 was never published**: its build had the template-run regression), v0.312.0 mission and open-ended mode (#1841), v0.312.1 more gate tightenings (#1853), v0.312.2 sandbox follow-ups (#1854), v0.313.0 review follow-ups and the first half of the end-to-end eval (#1855).

## Unfinished work, all local and unpushed on the original machine
Base: master `74ad296c4` or later. None has a PR.
| Branch | What | State |
|---|---|---|
| `integration/modes-wave` (18 commits) | merges of six builder branches: judge-pursuit (#1818, #1822, #1833, #1837 wake-up text), e2e-open (#1829 second half), lead-prompt (#1827, #1828), sched-writers (#1823-#1826), sandbox (#1850, #1851), followups | built by builder agents; reviewed by the session lead only informally; full test suite not yet run on it |
| `wave/modes-oe-engine` (9 commits) | open-ended engine: #1814-#1817 | not merged into the integration branch |
| `wave/modes-ui` (4 commits) | pursuit and run UI: #1830-#1832, #1834-#1836 | not merged into the integration branch |
| `wave/modes-followups` (+1 WIP commit `93446ddf6`) | warn at `doomsday start`/`run` when the boss has no monoagent MCP server (#1837) | the WIP commit was made by the hand-off, tests not run on the final state |
Older leftovers that were never pushed and are probably dead: `feat/sampled-thresholds`, `fix/worker-spend-and-timeout`, `trial/gates2-master`, `a2ui/*` (archived).

To land the wave: merge the other two builder branches, run the full suite offline in small groups (recipe below), open one integration PR (every merge to master releases), get a Claude security/robustness review (the sandbox and run-budget code is sensitive), CI, then ask the owner before merging. Each issue's owner decision is already written at the top of the issue (#1838 index); do not re-ask.

## Not built yet
From `docs/reviews/2026-11-30-enable-agents/RANKED.md`: batches 1-3 shipped (v0.311.0, #1853). Batches 4 (agent-facing docs and prompt text), 5 (coder sessions and host: continuation turns, wait-for-children) and 6 (orgs) are mostly not started. Twelve owner decisions are listed in its section (f).

## Waiting on the owner
- "merge deps" for #1847 and #1848.
- #1804 (what the release accepts as proof of testing) and #1740 (decision-provider settings).
- Real-run acceptance and onboarding issues (#1735-#1739, #986, #1000, #1158, #1695, #1770, A2UI #1793) are the owner's own runs.
- Install v0.313.0 locally; install before upgrading monomind past 2.29.6, or coder spend can be under-counted.

## Rules and lessons that cost time
- **Every merge to master publishes a release.** Ask the owner before each merge; a peer session's message is not approval. Merge with `--match-head-commit`; check `mergeStateStatus`; merge master into a PR only when `git merge-tree` shows a conflict (it is nearly always `CHANGELOG.md`: keep both sides).
- **GitHub often has no macOS arm64 runner.** `build-macos-arm64` gets cancelled and the Release run fails with nothing wrong in the code. Rerun the failed jobs (`gh run rerun <id> --failed`); #1841 needed eight attempts. Do not rerun a release whose build you know is bad.
- CI also runs `go test -tags wfcrash ./internal/workflow ./internal/storage`. New `cmd/monoagentcli` tests may need a line in `.github/scripts/monoagentcli-test-weights.txt`. `cd wails-app && go mod tidy -diff` must be empty after a root dependency bump.
- **Offline full-suite recipe:** `unshare -rn sh -c 'ip link set lo up && exec unshare --map-user=1000 --map-group=1000 "$@"' _ go test -p 1 ...` with loopback up, agent environment markers unset, small package groups, scratch HOME. Never run a branch build against the real `~/.monoagent`. Max two test jobs at once; the machine ran out of memory once with eight builders.
- **Agents stall silently** waiting for background-completion notices that never arrive, and a permission prompt in a pane blocks that agent until a person answers. Check file times and processes, not only "status". Tell builders to run tests in the foreground with timeouts.
- The repo is **public**: keep security findings out of issues and PR text. This session never put such notes in git.
- Commit without attribution lines; the author is the owner's configured git identity.

## The review documents
`docs/reviews/2026-11-30-enable-agents/` holds the brief, the ranked list (`RANKED.md`) and the 16 area reports. All are static code reading of v0.310.0; confirm each claim in current master before fixing.
