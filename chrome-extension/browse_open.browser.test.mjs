/**
 * An agent's `browser open` loads the page once and still records it from its
 * first request: create_tab with watch makes the tab blank, watches it, then
 * sends it to the address. Run through the unpacked extension in a real
 * Chrome, against a server that counts what it is asked.
 *
 * Skipped without Chrome, like the other browser tests.
 */

import { after, describe, it } from "node:test";
import assert from "node:assert/strict";
import { createServer } from "node:http";
import { findChrome } from "./browser_harness.mjs";
import { attach, sleep, start } from "./extension_harness.mjs";

const PAGE = `<!doctype html><meta charset="utf-8"><title>Once</title>
<script>console.warn("first load"); fetch("/data.json");</script>`;

const hits = {};
const server = createServer((req, res) => {
  const path = new URL(req.url, "http://x").pathname;
  hits[path] = (hits[path] || 0) + 1;
  if (path === "/start") {
    res.writeHead(302, { location: "/once" });
    return res.end();
  }
  if (path === "/data.json") return res.end("{}");
  res.writeHead(path === "/once" ? 200 : 404, { "content-type": "text/html; charset=utf-8" });
  res.end(path === "/once" ? PAGE : "not found");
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

describe("create_tab with watch", { skip: browser ? false : why, concurrency: 1 }, () => {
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
    const id = `open-${++n}`;
    await browser.cdp.evaluate(sw, `(handleCommand({ id: ${JSON.stringify(id)}, type: ${JSON.stringify(type)}, tabId: ${tabId}, params: ${JSON.stringify(params)} }), true)`);
    for (let t = 0; t < 20000; t += 50) {
      const r = await browser.cdp.evaluate(sw, `JSON.stringify(self.__responses[${JSON.stringify(id)}] || null)`);
      if (r !== "null") return JSON.parse(r);
      await sleep(50);
    }
    throw new Error(`no response to ${type}`);
  }

  it("loads the address once, redirect included, and records it from the start", async () => {
    await new Promise((r) => server.listen(0, "127.0.0.1", r));
    const base = `http://127.0.0.1:${server.address().port}`;
    const res = await command("create_tab", 0, { url: `${base}/start`, watch: true });
    assert.equal(res.success, true, res.error);
    assert.equal(res.data.watched, true);
    assert.equal(res.data.url, `${base}/once`);
    await sleep(500); // the page's fetch ends
    const tabId = res.data.tabId;
    const log = (await command("read_console", tabId, { origin: base })).data.entries.map((e) => e.text);
    assert.deepEqual(log.filter((t) => t === "first load"), ["first load"]);
    const requests = (await command("read_network", tabId, { origin: base })).data.entries.map((e) => [new URL(e.url).pathname, e.status]);
    assert.ok(requests.some(([p, s]) => p === "/once" && s === 200), JSON.stringify(requests));
    assert.ok(requests.some(([p]) => p === "/data.json"), JSON.stringify(requests));
    assert.deepEqual([hits["/start"], hits["/once"], hits["/data.json"]], [1, 1, 1]);
  });

  // What `browser back`, `forward` and `hover` send through the raw relay.
  it("the history and pointer calls of back, forward and hover work through chrome.debugger", async () => {
    const base = `http://127.0.0.1:${server.address().port}`;
    const tab = (await command("create_tab", 0, { url: `${base}/once?a`, watch: true })).data.tabId;
    await command("navigate", tab, { url: `${base}/once?b` });
    const cdp = async (method, params = {}) => {
      const r = await command("cdp", tab, { method, params });
      assert.equal(r.success, true, `${method}: ${r.error}`);
      return r.data.result;
    };
    const history = await cdp("Page.getNavigationHistory");
    const back = history.entries[history.currentIndex - 1];
    assert.equal(back.url, `${base}/once?a`);
    await cdp("Page.navigateToHistoryEntry", { entryId: back.id });
    await sleep(300);
    await command("wait_load", tab);
    assert.equal((await command("page_info", tab)).data.url, `${base}/once?a`);
    await cdp("Input.dispatchMouseEvent", { type: "mouseMoved", x: 5, y: 5, button: "none" });
  });
});
