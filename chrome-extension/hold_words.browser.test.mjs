/**
 * The words a click is held for, judged in a real Chrome by both page copies
 * (internal/browserctl/pagejs/holdwords.js with the Go list, and form_page.js),
 * on the cases the Go test reads too.
 *
 * Skipped without Chrome, like the other browser tests.
 */

import { after, describe, it } from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { findChrome, launch } from "./browser_harness.mjs";

const HERE = dirname(fileURLToPath(import.meta.url));
const CTL = join(HERE, "..", "internal", "browserctl");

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
after(async () => browser && (await browser.close()));

describe("held words in Chrome", { skip: browser ? false : why, concurrency: 1 }, () => {
  it("the click probe's and the form filler's judgement agree with the cases", async () => {
    const { held, free } = JSON.parse(await readFile(join(CTL, "testdata", "hold_words.json"), "utf8"));
    const go = await readFile(join(CTL, "holdwords.go"), "utf8");
    const list = go.slice(go.indexOf("var holdWords = []string{"), go.indexOf("\n}", go.indexOf("var holdWords = []string{")));
    const words = [...list.matchAll(/"([a-z]+)"/g)].map((m) => m[1]);
    const probe = (await readFile(join(CTL, "pagejs", "holdwords.js"), "utf8")).replace("(__HOLD_WORDS__)", `(${JSON.stringify(words)})`);
    await browser.evaluate(await readFile(join(HERE, "form_page.js"), "utf8"));
    const got = await browser.evaluate(`(() => { ${probe}
      const judge = (t) => [holdsWord(t), MonoFormPage.holdsWord(t)];
      return { held: ${JSON.stringify(held)}.filter((t) => judge(t).includes(false)), free: ${JSON.stringify(free)}.filter((t) => judge(t).includes(true)) };
    })()`);
    assert.deepEqual(got, { held: [], free: [] });
  });
});
