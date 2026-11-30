/**
 * Dialogs through the unpacked extension in a real Chrome: a click that opens a
 * confirm answers at once with dialog_open, other commands say so instead of
 * hanging, and the dialog command reads, accepts (by seq) and dismisses it.
 *
 * Skipped without Chrome, like the other browser tests.
 */

import { after, describe, it } from "node:test";
import assert from "node:assert/strict";
import { createServer } from "node:http";
import { findChrome } from "./browser_harness.mjs";
import { attach, sleep, start } from "./extension_harness.mjs";

const PAGE = `<!doctype html><meta charset="utf-8"><title>Dialog</title>
<button id="del" type="button" onclick="window.answers = (window.answers || []).concat(confirm('Delete it?')); document.title = 'answered ' + window.answers.join()">Delete</button>`;

const server = createServer((req, res) => {
  res.writeHead(200, { "content-type": "text/html; charset=utf-8" });
  res.end(PAGE);
});

const CHROME = findChrome();
let browser = null;
let why = "no Chrome found — set CHROME_PATH to run these";
if (CHROME && typeof WebSocket === "function") {
  try {
    browser = await start(CHROME);
  } catch (e) {
    why = `${CHROME} would not start: ${e.message.split("\n")[0]}`;
  }
}
after(async () => {
  if (browser) await browser.close();
  server.close();
});

describe("a page's dialog", { skip: browser ? false : why, concurrency: 1 }, () => {
  let sw;
  let n = 0;
  async function command(type, tabId, params = {}) {
    if (!sw) {
      sw = await attach(browser.cdp, { targetId: browser.worker.targetId });
      await browser.cdp.evaluate(
        sw,
        `(() => {
          self.__responses = {};
          sendResponse = (id, success, data, error) => { self.__responses[id] = { success, data, error }; };
          gate.observe({ kind: "reply", ok: true, data: { pong: true, account: { state: "ok" } } });
          return true;
        })()`
      );
    }
    const id = `dlg-${++n}`;
    await browser.cdp.evaluate(sw, `(handleCommand({ id: ${JSON.stringify(id)}, type: ${JSON.stringify(type)}, tabId: ${tabId}, params: ${JSON.stringify(params)} }), true)`);
    for (let t = 0; t < 15000; t += 50) {
      const r = await browser.cdp.evaluate(sw, `JSON.stringify(self.__responses[${JSON.stringify(id)}] || null)`);
      if (r !== "null") return JSON.parse(r);
      await sleep(50);
    }
    throw new Error(`no response to ${type}`);
  }

  it("answers a click at once, blocks the rest, and is accepted or dismissed", async () => {
    await new Promise((r) => server.listen(0, "127.0.0.1", r));
    const opened = await command("create_tab", 0, { url: `http://127.0.0.1:${server.address().port}/`, watch: true });
    assert.equal(opened.success, true, opened.error);
    const tab = opened.data.tabId;
    const title = async () => (await command("page_info", tab)).data.title;

    let started = Date.now();
    let click = await command("click", tab, { selector: "#del" });
    assert.match(click.error || "", /^dialog_open: the page opened a confirm dialog/);
    assert.ok(Date.now() - started < 10000, "the click did not wait for its timeout");
    const other = await command("text", tab, { selector: "#del" });
    assert.match(other.error || "", /^dialog_open: a confirm dialog is open/);
    const script = await command("cdp", tab, { method: "Runtime.evaluate", params: { expression: "1" } });
    assert.match(script.error || "", /^dialog_open/);
    const frames = await command("cdp", tab, { method: "Page.getFrameTree" });
    assert.match(frames.error || "", /^dialog_open/, "the frame tree waits for the page too");
    const status = (await command("dialog", tab, { action: "status" })).data;
    assert.deepEqual([status.open, status.type, status.message], [true, "confirm", "Delete it?"]);
    const wrong = await command("dialog", tab, { action: "accept", seq: status.seq + 1 });
    assert.match(wrong.error || "", /^dialog_changed/);
    assert.equal((await command("dialog", tab, { action: "dismiss" })).success, true);
    await sleep(200);
    assert.equal(await title(), "answered false");

    click = await command("click", tab, { selector: "#del" });
    assert.match(click.error || "", /^dialog_open/);
    const second = (await command("dialog", tab, { action: "status" })).data;
    assert.ok(second.seq > status.seq);
    assert.equal((await command("dialog", tab, { action: "accept", seq: second.seq })).success, true);
    await sleep(200);
    assert.equal(await title(), "answered false,true");
    assert.equal((await command("dialog", tab, { action: "status" })).data.open, false);
    assert.match((await command("dialog", tab, { action: "accept", seq: second.seq })).error, /^no_dialog/);
    assert.match((await command("dialog", tab, { action: "dismiss" })).error, /^no_dialog/);
    assert.equal((await command("text", tab, { selector: "#del" })).data.text, "Delete");
  });
});
