// The page scripts the CLI runs in an isolated world, put together from the Go
// sources the way internal/browserctl does it (probe_submit.go's formLibJS and
// pagejs/*.js, with __MONO_…__ filled in), for the browser tests.

import { readFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const CTL = join(dirname(fileURLToPath(import.meta.url)), "..", "internal", "browserctl");

export async function formLib() {
  const go = await readFile(join(CTL, "probe_submit.go"), "utf8");
  const head = "const formLibJS = `";
  const start = go.indexOf(head);
  const end = go.indexOf("`", start + head.length);
  if (start < 0 || end < 0) throw new Error("formLibJS not found in probe_submit.go");
  return go.slice(start + head.length, end);
}

/** pageScript is pagejs/<files> as the CLI evaluates them; sub and args fill the placeholders. */
export async function pageScript(files, { sub = "", args = {} } = {}) {
  const bodies = await Promise.all([].concat(files).map((f) => readFile(join(CTL, "pagejs", f), "utf8")));
  return `(() => {${await formLib()}${bodies.join("")}})()`
    .replaceAll("__MONO_SUB__", () => JSON.stringify(sub))
    .replace("__MONO_ARGS__", () => JSON.stringify(args));
}
