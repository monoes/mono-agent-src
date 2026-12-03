/**
 * An agent's `browser fill` on a real site (form_page.js apply, guarded): no
 * value carries a line break to a page that sends on one, and a dropdown answer
 * a click would be held for is left unchosen. Unguarded (a person's Fill form)
 * it fills as before.
 *
 * Skipped without Chrome, like the other browser tests.
 */

import { after, describe, it } from "node:test";
import assert from "node:assert/strict";
import { createServer } from "node:http";
import { readFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { findChrome, launch } from "./browser_harness.mjs";

const HERE = dirname(fileURLToPath(import.meta.url));

const PAGE = `<!doctype html><meta charset="utf-8">
<textarea name="msg" aria-label="Message"></textarea>
<select name="state" aria-label="State"><option>Draft</option><option value="live">Publish</option></select>
<select name="mode" aria-label="Mode"><option>Keep</option><option value="send">Now</option></select>
<select name="size" aria-label="Size"><option>S</option><option>M</option></select>
<script>
  window.sends = [];
  document.addEventListener("input", (e) => { if (/[\\r\\n\\u2028]/.test(e.target.value)) window.sends.push("break"); });
  document.addEventListener("change", (e) => { if (["live", "send"].includes(e.target.value)) window.sends.push(e.target.name); });
</script>`;

const CHROME = findChrome();
let browser = null;
let why = "no Chrome found — set CHROME_PATH to run these";
if (CHROME && typeof WebSocket === "function") {
  try {
    browser = await launch(CHROME);
  } catch (e) {
    why = `${CHROME} would not start: ${e.message.split("\n")[0]}`;
  }
}
const server = createServer((req, res) => {
  res.writeHead(200, { "content-type": "text/html; charset=utf-8" });
  res.end(PAGE);
});
after(async () => {
  if (browser) await browser.close();
  server.close();
});

describe("a guarded form fill in Chrome", { skip: browser ? false : why, concurrency: 1 }, () => {
  let base;
  const fill = async (options) => {
    if (!base) {
      await new Promise((r) => server.listen(0, "127.0.0.1", r));
      base = `http://127.0.0.1:${server.address().port}/`;
    }
    await browser.navigate(base);
    await browser.evaluate(await readFile(join(HERE, "form_page.js"), "utf8"));
    return browser.evaluate(`(() => {
      const ids = Object.fromEntries(MonoFormPage.scan().fields.map((f) => [f.name, f.id]));
      const done = MonoFormPage.apply([
        { id: ids.msg, value: "Dear all,\\r\\nplease see\\u2028attached.\\n" },
        { id: ids.state, value: "Publish" }, { id: ids.mode, value: "Now" }, { id: ids.size, value: "M" },
      ], ${JSON.stringify(options)});
      const val = (n) => document.querySelector("[name=" + n + "]").value;
      return { done, sends: window.sends, msg: val("msg"), state: val("state"), mode: val("mode"), size: val("size") };
    })()`);
  };

  it("delivers no line break and chooses nothing that would send", async () => {
    const r = await fill({ guarded: true });
    assert.deepEqual(r.sends, []);
    assert.deepEqual([r.msg, r.state, r.mode, r.size], ["Dear all, please see attached.", "Draft", "Keep", "M"]);
    assert.deepEqual([r.done.filled, r.done.held], [2, 2]);
  });

  it("a person's fill is as it was", async () => {
    const r = await fill({});
    assert.deepEqual([r.state, r.mode, r.done.filled, r.done.held], ["live", "send", 4, 0]);
    assert.ok(r.sends.includes("break") && r.sends.includes("state"), "the page would send: the check proves something");
  });
});
