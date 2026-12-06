# Investigation brief: what would enable agents more in mono-agent

The owner asked (2026-11-30): investigate improvements, "put security and limiting stuff aside, just look for stuff that enable agents more".

You are one of 12 investigators, each with one area. Your goal: find the changes that would let agents do more, do it more reliably, or do it with less friction: missing tools and commands, missing context, dead ends, things only a person or the GUI can do for no capability reason, broken or half-wired features, poor error messages that stop an agent, wasted turns and cost, missing parallelism, missing integrations.

Out of scope: do not propose new restrictions, gates, approvals, sandboxing or security hardening. Where an existing limit blocks an agent, you may note it in one line under "Blocked by a deliberate limit" so the owner knows; do not design around it and change nothing.

## Where to look
- Code: `/home/monoes/scratch/wt-enable` (read-only snapshot of origin/master, v0.310.0). The main checkout is on an older branch: monograph results point there, so confirm every claim in the snapshot.
- Pending work, already done, do not report again: PR #1841 (branch origin/integration/modes-1128) and the issues indexed in #1838.
- Open issues: `gh issue list -R monoes/mono-agent-src --state open --limit 100` and `gh issue view N -R monoes/mono-agent-src`. Link an existing issue instead of reporting it as new.
- The agent runner is monomind (`/home/monoes/projects/monoes/monomind`, read only). Mark findings that belong there.

## Rules
- Read only. Do not change code, create branches, build, run tests, run `monoagentcli` or any app binary, start servers or browsers, or write anything to GitHub.
- Never read `~/.monoagent`, secrets or `.env` files.
- Do not start sub-agents. Machine memory is shared with other sessions.
- Write only your report file.
- No personal details about the owner in any web search or fetch.

## Report
Write `/home/monoes/scratch/enable-review-2026-11-30/<your-area>.md`, at most 150 lines:
1. Three-line summary.
2. Findings ranked by value, at most 12. For each: title; what an agent cannot do or does badly today; evidence (`file:line`, checked in the snapshot); proposed change; effort S/M/L; "verified in code" or "inferred"; related issue if any.
3. "Blocked by a deliberate limit" (short, optional).
4. What you did not check.

Say plainly when something is inferred. When the file is written, end your turn with one line: `REPORT DONE: <path>`.
