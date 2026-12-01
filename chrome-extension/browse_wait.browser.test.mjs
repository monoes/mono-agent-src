/**
 * One look of `browser wait` in a real Chrome (pagejs/wait.js), and scrolling
 * inside an element (content.js).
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

const PAGE = `<!doctype html><meta charset="utf-8"><title>Wait</title>
<div id="out">Order <b>placed</b></div><div id="spin" style="display:none">loading</div><div id="ghost" hidden>ghost text</div>
<input id="pw" type="password" value="SECRET-pw">
<div id="list" style="height:50px;overflow:auto"><div style="height:500px">rows</div></div><div style="height:3000px"></div>`;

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

describe("browser wait and scroll in Chrome", { skip: browser ? false : why, concurrency: 1 }, () => {
  let ready;
  const setup = () =>
    (ready ||= new Promise((r) => server.listen(0, "127.0.0.1", r)).then(() => browser.navigate(`http://127.0.0.1:${server.address().port}/`)));
  const look = async (args) => {
    await setup();
    return browser.evaluate(await pageScript(["mask.js", "wait.js"], { args: { selector: "", text: "", gone: "", any: null, ...args } }));
  };

  it("sees visible text, gone elements and the first of several", async () => {
    assert.equal((await look({ text: "Order placed" })).ok, true);
    assert.equal((await look({ text: "Order placed", selector: "#out" })).ok, true);
    assert.equal((await look({ text: "Order placed", selector: "#list" })).ok, false);
    for (const text of ["ghost text", "loading", "SECRET"]) assert.equal((await look({ text })).ok, false, text);
    assert.equal((await look({ gone: "#spin" })).ok, true);
    assert.equal((await look({ gone: "#out" })).ok, false);
    assert.deepEqual(await look({ any: ["#spin", "#out"] }), { ok: true, which: "#out" });
    assert.match((await look({ gone: "p..x" })).badSelector, /selector/i);
    const quiet = await look({});
    assert.equal(quiet.ok, true);
    assert.ok(quiet.quiet >= 0);
  });

  it("scrolls the page and inside a list", async () => {
    await setup();
    const src = await readFile(join(HERE, "content.js"), "utf8");
    const start = src.indexOf("function scrollAction(");
    const fn = src.slice(start, src.indexOf("\n}\n", start) + 3);
    const scroll = (params) =>
      browser.evaluate(`(() => { const resolveElement = ({ selector }) => document.querySelector(selector); ${fn}
        return scrollAction(${JSON.stringify({ behavior: "instant", ...params })}); })()`);
    const page = await scroll({ y: 400 });
    assert.equal(page.scrollY, 400);
    assert.ok(page.height > 3000);
    const inside = await scroll({ selector: "#list", within: true, y: 100 });
    assert.deepEqual([inside.within, inside.scrollY, inside.height], [true, 100, 500]);
    assert.equal((await scroll({ y: -(1 << 30) })).scrollY, 0);
  });
});
