/**
 * An agent's capture of a real page carries no secret the agent's text and
 * html reads would not hand out (capture_mask.js); a person's capture is as it
 * was.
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

// What no agent may read, by where it sits.
const SECRETS = [
  "4111 1111 1111 1111", "4111111111111111", "4242 4242 4242 4242", "5555555555554444", "378282246310005",
  "sk-live-EDITOR", "TOKEN-IN-EDITOR", "REC-IN-TABLE", "PW-VALUE", "HIDDEN-VALUE", "DISC-EDITOR",
];

const PAGE = `
  <title>Billing for 4242 4242 4242 4242</title>
  <meta name="description" content="card 4111111111111111 is on file">
  <article><h1>Account settings</h1>
  <p>Your card 4111 1111 1111 1111 is on file for the yearly plan, renewed each spring. Order 1234567890123.</p>
  <p>The ordinary text of the page stays readable, with enough words that it is plainly the article.</p>
  <p>Split card: <span>3782</span><span>82246310005</span></p>
  <div contenteditable="true" aria-label="API key">sk-live-EDITOR</div>
  <div contenteditable="true" id="api_token">TOKEN-IN-EDITOR</div>
  <div contenteditable="true" aria-label="Notes">an ordinary note anyone may read</div>
  <div contenteditable="true" aria-label="Secret answer"><p><b id="deep">DISC-EDITOR</b></p></div>
  <table><tr><th>Card</th><th>Owner</th></tr>
  <tr><td>5555555555554444</td><td>Ada Lovelace</td></tr>
  <tr><td><div contenteditable="true" aria-label="Recovery code">REC-IN-TABLE</div></td><td>Grace Hopper</td></tr>
  <tr><td>none</td><td>Alan Turing</td></tr></table>
  <input type="password" value="PW-VALUE"><input type="hidden" name="csrf" value="HIDDEN-VALUE">
  </article>`;

const FILES = [
  "markdown.js", "readable.js", "capture_meta.js", "tables.js", "adapters/util.js", "adapters/registry.js",
  "adapters/youtube.js", "adapters/arxiv.js", "adapters/twitter.js", "adapters/github.js", "adapters/chat.js",
  "adapters/pdf.js", "adapters/extract_items.js", "capture_mask.js", "capture_page.js",
];

async function extract(opts, select = "") {
  await browser.navigate("about:blank");
  await browser.evaluate(`document.documentElement.innerHTML = ${JSON.stringify(PAGE)}; document.title = "Billing for 4242 4242 4242 4242"`);
  for (const f of FILES) {
    const source = await readFile(join(HERE, f), "utf8").catch((e) => (f === "capture_mask.js" ? "" : Promise.reject(e)));
    await browser.evaluate(source);
  }
  if (select) {
    await browser.evaluate(`getSelection().selectAllChildren(document.querySelector(${JSON.stringify(select)}))`);
  }
  return JSON.parse(await browser.evaluate(`JSON.stringify(MonoCapturePage.extract(${JSON.stringify(opts)}))`));
}

const found = (result) => SECRETS.filter((s) => JSON.stringify(result).includes(s));

describe("an agent's capture in Chrome", { skip: browser ? false : why, concurrency: 1 }, () => {
  it("masks card numbers and secret editors everywhere in what is extracted", async () => {
    const got = await extract({ mask: true, tables: true });
    assert.deepEqual(found(got), []);
    assert.match(got.markdown, /ordinary text of the page stays readable/);
    assert.match(got.markdown, /an ordinary note anyone may read/);
    assert.match(got.markdown, /1234567890123/, "an order number is not a card number");
    assert.equal(got.tables.length, 1);
    assert.match(got.tables[0].csv, /Grace Hopper/);
  });

  it("masks a selection inside, or around, a secret editor", async () => {
    for (const select of ["#deep", "#api_token", "article"]) {
      const got = await extract({ mask: true, selection: true }, select);
      assert.deepEqual(found(got), [], `selecting ${select}`);
      assert.equal(got.selectionFound, true, select);
    }
  });

  it("leaves a person's capture as it was", async () => {
    const got = await extract({ tables: true });
    for (const s of ["4111 1111 1111 1111", "sk-live-EDITOR", "5555555555554444"]) assert.ok(found(got).includes(s), s);
  });
});
