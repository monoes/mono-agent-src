package desktopctl

// Ladder is the order an agent tries things in. Each step costs more than the
// one before it.
const Ladder = "Climb only as far as you must: (1) browser_* for anything in a web page; " +
	"(2) desktop elements: see, then act on an element id; " +
	"(3) only when the app lists no control: a screenshot with OCR (see --screenshot --ocr), then a point (act click --point) or a stroke (act draw --path); " +
	"(4) watch, only when something changes by itself (video, progress, games)."

// ladderReference is the part of the `desktop` topic on the ladder, watching,
// the agents and updating the helper.
const ladderReference = `THE LADDER
` + Ladder + `

WATCH
MCP desktop_watch (app, seconds, interval_ms, window) returns the frames as
images. CLI: monoagentcli desktop watch <app> [--seconds N] [--interval MS]
[--window id] [--json] prints their paths. Only frames that differ from the one
before are kept, each with its time since the start. At most 60 seconds, 250 ms
or more between captures (defaults 10 s and 1000 ms), 12 frames. No video, no
sound. It has the rules of a screenshot (no browsers, allowed apps only), stop
ends it at once with nothing returned, and it is recorded.

AGENTS
Claude Code, Codex and agy use the same tools through the monoagent MCP server,
or the CLI from their shell. ` + "`monoagentcli doctor setup --mcp`" + ` registers all
three (and Gemini CLI, opencode) as ` + "`monoagentcli mcp --allow-mutations`" + `; without
that flag desktop_request and desktop_act are not served. ` + "`monoagentcli doctor`" + `
reports a registration that lacks it.

UPDATING THE HELPER
When the helper inside the app differs from the installed one, the app's
desktop control step offers "Update the helper" (the administrator dialog, your
rules kept). macOS then asks for the helper's permissions again. An older
helper answers "unknown operation" to what it does not know.
`
