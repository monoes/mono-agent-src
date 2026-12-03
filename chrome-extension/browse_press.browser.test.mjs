/**
 * `monoagentcli browser press` in a real Chrome: the focus script the CLI runs
 * (internal/browserctl/pagejs/focus.js) says rightly what a key would do, and
 * a real key (Input.dispatchKeyEvent, as the CLI sends it) runs the browser's
 * own Enter and Tab, which a page-script event never did.
 *
 * Skipped without Chrome, like the other browser tests.
 */

import { after, describe, it } from "node:test";
import assert from "node:assert/strict";
import { createServer } from "node:http";
import { findChrome, launch } from "./browser_harness.mjs";
import { pageScript } from "./browse_pagejs.mjs";

const PAGE = `<!doctype html><meta charset="utf-8">
<form id="search"><input id="q" name="q"><input id="other" name="o"><button id="go">Search</button></form>
<form id="one"><input id="solo" name="solo"></form>
<form id="two"><input id="t1" name="a"><input id="t2" name="b"></form>
<form id="off"><input id="dis" name="d"><button disabled>Send</button></form>
<form id="img"><input id="im" name="i"><input type="image" id="imgbtn" alt="go"></form>
<form id="box"><input type="checkbox" id="check" name="c"><input type="submit" id="sub" value="OK"></form>
<input id="loose"><input id="num" type="number"><select id="pick"><option>a</option><option>b</option></select><textarea id="memo"></textarea><div id="rich" contenteditable="true">x</div>
<input type="file" id="file"><a id="link" href="#x">Docs</a><button id="menu" type="button">Menu</button><iframe id="frame" srcdoc="<input>"></iframe>
<div id="plain">text</div><div id="host"></div>
<script>
  window.sent = [];
  document.addEventListener("submit", (e) => { e.preventDefault(); window.sent.push(e.target.id); }, true);
  document.getElementById("host").attachShadow({ mode: "open" }).innerHTML = "<input id='deep'>";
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

describe("browser press in Chrome", { skip: browser ? false : why, concurrency: 1 }, () => {
  let ready;
  const setup = () =>
    (ready ||= new Promise((r) => server.listen(0, "127.0.0.1", r)).then(() => browser.navigate(`http://127.0.0.1:${server.address().port}/`)));
  const focus = async (id, want = "") => {
    await setup();
    await browser.evaluate(`document.activeElement.blur(); ${id ? `document.getElementById(${JSON.stringify(id)}).focus()` : ""}`);
    return browser.evaluate(await pageScript("focus.js", { sub: want }));
  };
  const key = async (params) => {
    await browser.session.send("Input.dispatchKeyEvent", { type: params.text ? "keyDown" : "rawKeyDown", ...params });
    await browser.session.send("Input.dispatchKeyEvent", { ...params, type: "keyUp", text: undefined });
  };
  const ENTER = { key: "Enter", code: "Enter", windowsVirtualKeyCode: 13, nativeVirtualKeyCode: 13, text: "\r", unmodifiedText: "\r" };

  it("says which Enter would submit a form, through which button", async () => {
    const q = await focus("q");
    assert.deepEqual([q.kind, q.arrows, q.implicit, q.form.submitter, q.form.selector], ["field", true, true, "#go", "#search"]);
    for (const [id, implicit, submitter] of [
      ["solo", true, ""], // no button, one field
      ["t1", false], // no button, two fields: Enter does nothing
      ["dis", false], // its default button is disabled
      ["im", true, "#imgbtn"], // an image button is not in form.elements
      ["check", true, "#sub"],
    ]) {
      const f = await focus(id);
      assert.equal(f.implicit, implicit, `${id}: ${JSON.stringify(f)}`);
      if (implicit) assert.equal(f.form.submitter, submitter, id);
    }
  });

  it("tells fields, message boxes, dropdowns, controls, frames and the rest apart", async () => {
    for (const [id, kind, arrows] of [
      ["loose", "field", true], ["num", "field", false], ["pick", "choice", false], ["memo", "multiline", true],
      ["rich", "multiline", true], ["link", "control", false], ["menu", "control", false], ["frame", "frame", false],
      ["file", "other", true],
    ]) {
      const f = await focus(id);
      assert.deepEqual([f.kind, !!f.arrows, f.implicit], [kind, arrows, false], `${id}: ${JSON.stringify(f)}`);
    }
    assert.equal((await focus("")).kind, "none");
    await setup();
    await browser.evaluate(`document.getElementById("host").shadowRoot.getElementById("deep").focus()`);
    assert.equal((await browser.evaluate(await pageScript("focus.js", {}))).kind, "other");
  });

  it("says when the element aimed at did not take the focus", async () => {
    assert.equal((await focus("q", "#q")).onTarget, true);
    assert.equal((await focus("q", "#search")).onTarget, true);
    assert.equal((await focus("q", "#plain")).onTarget, false);
    assert.equal((await focus("", "#plain")).onTarget, false);
  });

  it("a real Enter submits and a real Tab moves the focus; a script's does neither", async () => {
    await focus("q");
    await browser.evaluate(`window.sent = []; for (const t of ["keydown","keypress","keyup"])
      document.getElementById("q").dispatchEvent(new KeyboardEvent(t, { key: "Enter", keyCode: 13, bubbles: true }))`);
    assert.deepEqual(await browser.evaluate("window.sent"), []);
    await key(ENTER);
    assert.deepEqual(await browser.evaluate("window.sent"), ["search"]);
    await key({ key: "Tab", code: "Tab", windowsVirtualKeyCode: 9, nativeVirtualKeyCode: 9 });
    assert.equal(await browser.evaluate("document.activeElement.id"), "other");
    await key({ key: "a", code: "KeyA", windowsVirtualKeyCode: 65, nativeVirtualKeyCode: 65, text: "a", unmodifiedText: "a" });
    assert.equal(await browser.evaluate("document.activeElement.value"), "a");
    await key({ key: "a", code: "KeyA", windowsVirtualKeyCode: 65, nativeVirtualKeyCode: 65, modifiers: 2, commands: ["selectAll"] });
    await key({ key: "Backspace", code: "Backspace", windowsVirtualKeyCode: 8, nativeVirtualKeyCode: 8 });
    assert.equal(await browser.evaluate("document.activeElement.value"), "");
  });
});
