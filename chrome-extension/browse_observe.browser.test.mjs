/**
 * `browser observe` and --ref in a real Chrome: the scripts the CLI runs
 * (jevpick's snapshot.js with internal/browserctl/pagejs/observe.js and
 * ref.js). Elements are numbered with a selector that finds them again, no
 * secret value leaves the page, and a changed element no longer passes.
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
import { pageScript } from "./browse_pagejs.mjs";

const HERE = dirname(fileURLToPath(import.meta.url));

const PAGE = `<!doctype html><meta charset="utf-8"><title>Shop</title>
<h1>Cart</h1>
<a href="/item?id=7&session=SECRET-session-000000000">Blue shoe</a>
<form id="f">
  <label>Email <input id="mail" value="ann@example.com"></label>
  <input type="password" id="pw" value="SECRET-pw">
  <input type="hidden" value="SECRET-hidden">
  <input aria-label="Card number" id="cc" value="SECRET-cc 4111111111111111">
  <textarea id="note" name="note">hello</textarea>
  <textarea id="tok" name="api_token">SECRET-token</textarea>
  <label>Notes <textarea id="inside" name="secret_note">SECRET-in-label</textarea></label>
  <div id="by">Ref <textarea id="secret-box">SECRET-labelledby</textarea></div><input id="byinput" aria-labelledby="by">
  <label>Size <select id="size"><option>S</option><option selected>M</option></select></label>
  <input type="checkbox" id="gift" aria-label="Gift">
  <button type="button" id="buy">Buy now</button>
  <button type="button" role="menuitemcheckbox" id="pin">Pin</button>
  <div role="button" tabindex="0" id="wrap">Edit <textarea name="secret_pin">SECRET-in-control</textarea></div>
</form>
<div style="height:3000px"></div><button id="far">Below the fold</button>`;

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

/** observeScript is observeJS of observe.go: the page scripts, then jevpick's ProjectScript. */
async function observeScript() {
  const snapshot = await readFile(join(HERE, "..", "internal", "jevpick", "snapshot.js"), "utf8");
  const lib = await pageScript(["mask.js", "ref.js", "observe.js"], { args: { max: 6000 } });
  const body = lib.slice(0, lib.lastIndexOf("})()"));
  return `${body}return (() => { const state=${snapshot}; if (!state) return null; return (project)(state, window.__jevFast.nodes); })();})()`;
}

describe("browser observe in Chrome", { skip: browser ? false : why, concurrency: 1 }, () => {
  let seen;
  const observe = async () => {
    if (!seen) {
      await new Promise((r) => server.listen(0, "127.0.0.1", r));
      await browser.session.send("Emulation.setDeviceMetricsOverride", { width: 1200, height: 800, deviceScaleFactor: 1, mobile: false });
      await browser.navigate(`http://127.0.0.1:${server.address().port}/`);
      seen = await browser.evaluate(await observeScript());
    }
    return seen;
  };

  it("numbers what is on screen, each with a selector that finds it", async () => {
    const o = await observe();
    const by = Object.fromEntries(o.elements.map((e) => [e.label, e]));
    assert.ok(by.Notes && by.Ref, "a label is named without the content of a box inside it");
    assert.deepEqual([by["Blue shoe"].kind, by.Email.kind, by.Email.value, by.Size.kind, by.Size.value, by.Size.options.join()],
      ["click", "fill", "ann@example.com", "select", "M", "S,M"], JSON.stringify(o.elements));
    assert.equal(by["Buy now"].selector, "#buy");
    assert.equal(by.Pin.role, "menuitemcheckbox", "a choice is named as one, whatever its tag");
    assert.equal(by.note.value, "hello", "a box with no label is named by its name, not its content");
    assert.ok(!by["Below the fold"], "only the viewport");
    assert.ok(o.text.includes("Cart"));
    for (const e of o.elements) assert.equal(await browser.evaluate(`document.querySelectorAll(${JSON.stringify(e.selector)}).length`), 1, e.selector);
  });

  it("carries no password, hidden, card or token value", async () => {
    const o = await observe();
    const all = JSON.stringify({ ...o, elements: o.elements.map(({ href, ...e }) => e) });
    assert.doesNotMatch(all, /SECRET|4111/);
    assert.ok(!o.elements.some((e) => e.selector === "#pw"), "password fields are not listed");
    assert.equal(o.elements.find((e) => e.selector === "#cc").value, "•••");
    assert.equal(o.elements.find((e) => e.selector === "#tok").value, "•••");
  });

  it("an element is recognised again until it becomes another one", async () => {
    const o = await observe();
    const check = async (selector, sig) => {
      const go = await readFile(join(HERE, "..", "internal", "browserctl", "observe.go"), "utf8");
      const tail = go.slice(go.indexOf("refBodyJS + `") + "refBodyJS + `".length, go.indexOf("})()`", go.indexOf("refBodyJS + `")));
      const lib = await pageScript(["mask.js", "ref.js"]);
      const script = `${lib.slice(0, lib.lastIndexOf("})()"))}${tail.replace("__MONO_ARGS__", JSON.stringify({ selector, sig }))}})()`;
      return browser.evaluate(script);
    };
    const buy = o.elements.find((e) => e.selector === "#buy");
    const mail = o.elements.find((e) => e.selector === "#mail");
    assert.deepEqual(await check(buy.selector, buy.sig), { found: true, same: true });
    await browser.evaluate(`document.getElementById("mail").value = "typed since"`);
    assert.deepEqual(await check(mail.selector, mail.sig), { found: true, same: true }, "typing keeps the ref");
    await browser.evaluate(`document.getElementById("buy").textContent = "Delete account"`);
    assert.deepEqual(await check(buy.selector, buy.sig), { found: true, same: false });
    await browser.evaluate(`document.getElementById("buy").remove()`);
    assert.deepEqual(await check(buy.selector, buy.sig), { found: false, same: false });
  });
});
