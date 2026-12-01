/**
 * What `browser text|html|attr|count` can see, in a real Chrome: the scripts
 * the CLI runs (internal/browserctl/pagejs/mask.js and read.js). Visible
 * content only; no password, hidden, secret-looking or card values; no
 * scripts or unlisted attributes; bounded.
 *
 * Skipped without Chrome, like the other browser tests.
 */

import { after, describe, it } from "node:test";
import assert from "node:assert/strict";
import { createServer } from "node:http";
import { findChrome, launch } from "./browser_harness.mjs";
import { pageScript } from "./browse_pagejs.mjs";

// Every value that must never be read carries "SECRET".
const PAGE = `<!doctype html><html><head><meta charset="utf-8"><title>Account 4111 1111 1111 1111</title>
<meta name="csrf-token" content="SECRET-meta"></head><body>
<h1>Your <b>account</b></h1>
<p id="intro" data-session="SECRET-data" onclick="x='SECRET-handler'" style="color:red">Hello   <span>Ann</span>.</p>
<script>window.token = "SECRET-script";</script><style>.x{content:"SECRET-style"}</style><noscript>SECRET-noscript</noscript>
<template><p>SECRET-template</p></template>
<div style="display:none">SECRET-none</div><div style="visibility:hidden">SECRET-invisible <span style="visibility:visible">shown child</span></div>
<div style="opacity:0">SECRET-transparent</div><div hidden>SECRET-hidden-attr</div>
<ul><li class="item">one</li><li class="item">two</li><li class="item" style="display:none">SECRET-item</li></ul>
<form id="f" action="/save?token=SECRET-action-token-123456789" method="post">
  <input id="mail" name="email" value="old@example.com">
  <input type="password" id="pw" name="pw" value="SECRET-pw">
  <input type="password" id="pw2" name="pw2">
  <input type="hidden" id="csrf" name="csrf" value="SECRET-hidden">
  <input id="key" aria-label="API key" value="SECRET-apikey">
  <input id="otp" name="otp_code" value="SECRET-otp">
  <input id="cc" autocomplete="cc-number" value="SECRET-cc">
  <input id="plaincard" name="ref" value="4111111111111111">
  <input id="dots" name="x" style="-webkit-text-security:disc" value="SECRET-dots">
  <textarea id="memo" name="memo">typed note 4111-1111-1111-1111</textarea>
  <textarea id="seed" name="recovery_phrase">SECRET-seed words</textarea>
  <div id="editor" contenteditable="true" aria-label="Secret note">SECRET-editor</div>
  <select id="country" name="country"><option value="de">Germany</option><option value="fr" selected>France</option></select>
  <select id="exp" name="cc-exp-month"><option value="SECRET-m1">01</option><option value="12" selected>12</option></select>
  <input type="checkbox" id="news" name="news" checked>
  <button id="save" value="go">Save</button>
</form>
<p id="pan">Card 4111 <span>1111 1111</span> 1111, order 1234567812345678</p>
<a id="reset" href="/reset?token=SECRET-link-token-0123456789&page=2">Reset</a>
<a id="mailto" href="mailto:a@example.com?body=x">Mail</a>
<div id="shadow"></div><iframe id="frame" srcdoc="<p>SECRET-frame</p>"></iframe>
<div id="long"></div>
<script>
  document.getElementById("mail").value = "new@example.com";
  document.getElementById("pw2").value = "SECRET-typed-pw";
  document.getElementById("shadow").attachShadow({ mode: "open" }).innerHTML = "<p>in the shadow</p>";
  document.getElementById("long").textContent = "word ".repeat(5000);
</script></body></html>`;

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

describe("reading a page in Chrome", { skip: browser ? false : why, concurrency: 1 }, () => {
  let ready;
  let base;
  const read = async (mode, selector = "body", extra = {}) => {
    ready ||= new Promise((r) => server.listen(0, "127.0.0.1", r)).then(() => {
      base = `http://127.0.0.1:${server.address().port}`;
      return browser.navigate(`${base}/`);
    });
    await ready;
    const args = { mode, selector, all: false, limit: 50, max: 100000, name: "", ...extra };
    return browser.evaluate(await pageScript(["mask.js", "read.js"], { args }));
  };

  it("text is what a person sees, with no secret in it", async () => {
    const r = await read("text", "body", { max: 200000 });
    const text = r.items[0];
    assert.doesNotMatch(text, /SECRET/);
    assert.doesNotMatch(text, /4111/);
    assert.doesNotMatch(r.title, /4111/);
    for (const want of ["Your account", "Hello Ann.", "shown child", "one\ntwo", "in the shadow", "order 1234567812345678", "Card •••"]) {
      assert.ok(text.includes(want), `missing ${JSON.stringify(want)} in ${text.slice(0, 600)}`);
    }
  });

  it("html has no code, hidden field, unlisted attribute or secret", async () => {
    const r = await read("html", "body", { max: 200000 });
    const all = JSON.stringify(r.items);
    // The reset link's query is the CLI's to redact; nothing else is left.
    assert.doesNotMatch(all.replace(/SECRET-(link|action)-token-\d+/g, "x"), /SECRET/);
    // A card number split over elements stays split, as on screen (text masks it whole).
    assert.doesNotMatch(all, /4111111111111111|4111-1111|data-session|onclick|"style"|"script"|csrf/);
    assert.ok(all.includes("new@example.com") && !all.includes("old@example.com"), "a field's current value");
    assert.ok(all.includes('["id","intro"]') && all.includes('["selected","true"]'), all.slice(0, 400));
    const exp = await read("html", "#exp");
    assert.doesNotMatch(JSON.stringify(exp.items), /option|"12"/, "a secret list says neither its choices nor which is chosen");
  });

  it("text and attr of a field give its value, secrets masked", async () => {
    for (const [id, want] of [
      ["mail", "new@example.com"], ["pw", "•••"], ["pw2", "•••"], ["key", "•••"], ["otp", "•••"], ["cc", "•••"],
      ["plaincard", "•••"], ["dots", "•••"], ["memo", "•••"], ["seed", "•••"], ["editor", "•••"], ["country", "France"], ["exp", "•••"],
    ]) {
      assert.equal((await read("text", `#${id}`)).items[0], want, `text of ${id}`);
      if (id === "editor") continue;
      assert.equal((await read("attr", `#${id}`, { name: "value" })).items[0], want, `value of ${id}`);
    }
    assert.equal((await read("attr", "#news", { name: "checked" })).items[0], "true");
    assert.equal((await read("attr", "#save", { name: "value" })).items[0], "go");
    assert.equal((await read("attr", "#intro", { name: "href" })).items[0], null);
    assert.equal((await read("attr", "#reset", { name: "href" })).items[0], `${base}/reset?token=SECRET-link-token-0123456789&page=2`);
  });

  it("an attribute that is not handed out is refused", async () => {
    for (const name of ["data-session", "onclick", "style", "content", "nonce", "srcdoc"]) {
      const r = await read("attr", "#intro", { name });
      assert.equal(r.notReadable, true, name);
      assert.equal(r.items, undefined);
    }
  });

  it("hidden elements are not matched or counted", async () => {
    assert.equal((await read("count", "li.item")).matches, 2);
    for (const sel of ["#csrf", "input[type=hidden]", "[hidden]", "meta", "script"]) {
      const r = await read("html", sel);
      assert.deepEqual([r.matches, r.items, r.hidden], [0, [], true], sel);
    }
    assert.equal((await read("count", "#nope")).hidden, false);
    assert.match((await read("count", "li..x")).badSelector, /selector/i);
  });

  it("is bounded, and says when it cut", async () => {
    const r = await read("text", "#long", { max: 100 });
    assert.deepEqual([r.items[0].length, r.truncated], [100, true]);
    const h = await read("html", "body", { max: 300 });
    assert.equal(h.truncated, true);
    assert.ok(JSON.stringify(h.items).length < 2000);
    const some = await read("text", "li.item", { all: true, limit: 1 });
    assert.deepEqual([some.items, some.truncated, some.matches], [["one"], true, 2]);
  });
});
