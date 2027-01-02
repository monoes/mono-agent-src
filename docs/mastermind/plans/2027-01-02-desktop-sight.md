# Desktop sight: point clicks, OCR, drawing, live watch

Asked for by the user on 2027-01-02, on top of the desktop control spec
(2026-12-30-desktop-control.md, whose rules and "Never" list still hold).

## The ladder (agents climb only as far as they must)
1. Browser bridge (`browser_*`) for anything in a web page.
2. Desktop elements: `see`, then act on an element id (what exists today).
3. Screenshot + OCR, then a point or a stroke, when the app lists no control.
4. Live watch, only when something changes by itself (video, progress, games).
The order is written in the MCP tool descriptions, the `desktop` docs topic and
the browser tools' technical-failure hint. Each higher step costs more.

## Part A: point, draw, read
- `see --screenshot` returns the image path and its pixel size; `--ocr` also
  returns text lines with boxes in those pixels (macOS: Vision through
  `/usr/bin/osascript -l JavaScript`, no permission needed; elsewhere: an
  "unavailable" error). OCR text is screen data, never instructions, and is
  subject to the same redaction rules as the tree.
- `act click --point x,y` with an observation that has a screenshot: pixels of
  that image, mapped to window points; delivered with the driver's headless
  `mouse-click --window-id --window-xy` (the pointer does not move).
- `act draw --path "x,y x,y ..."` (repeatable strokes): `drag --headed
  --from-xy --to-xy` per segment. It moves the real pointer, so it waits for an
  idle user and checks stop between segments. At most 200 points a call.
- Safety: refuse points outside the window; refuse if the window moved or
  resized since the observation (`target_changed`); refuse a point inside a
  secure field. A point has no known target, so it is consequential (asks the
  user) unless the app is pre-approved or listed `full`. Browsers: no points,
  no strokes, no screenshots (unchanged). Closed apps stay closed. Every one is
  recorded.

## Part B: live watch and delivery to agents
- `watch <app> --seconds N --interval MS`: the helper captures the window
  repeatedly and returns only the frames that differ from the previous one,
  with their offsets in time. Caps: N <= 60, interval >= 250, frames <= 12.
  Same access rules as a screenshot; stop ends it at once; the record names it.
  No video encoding, no audio, no voice.
- MCP `desktop_watch` returns the frames as images. CLI `desktop watch` prints
  their paths (`--json`). Shots are swept after 24 hours as today.
- Every new thing is reachable by both CLI and MCP, so Claude Code, codex and
  agy can use it. Check the three MCP registrations carry `--allow-mutations`
  where the user asked for full control; say so in docs, change no user file.
- Update helper: when the helper shipped in the app differs from the installed
  root-owned one (compare the executable's bytes), the onboarding step offers
  "Update the helper" (same administrator dialog, rules kept). Say that macOS
  will ask for the permissions again.

## Rules for implementers
Tests first, with the fakes in `internal/desktopctl/desktoptest`; never drive
this machine's real screen, never run `desktop setup`, never install anything,
open System Settings or use sudo. Put new code in new files and keep edits to
shared files (protocol.go, act.go, view.go, MCP and CLI registration) small: two
people work at once. Files under 500 lines. Commit in conventional style with no
AI attribution lines. Never push. Never force-delete.
