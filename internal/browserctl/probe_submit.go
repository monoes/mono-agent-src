package browserctl

import (
	"encoding/json"
	"strings"
)

// The page scripts of the submit gate. formLibJS is shared:
//
//   - summarize: a form's action, method and fields for the approval card.
//     Sensitive values are masked the way submit_guard masks them (password
//     and hidden fields, card-like autocomplete, a name or id saying card,
//     cvv, iban, ssn, secret, token, passw, otp or the word pin, and any
//     value holding a card number: 13 to 19 digits passing the Luhn check).
//     It shows at most 60 fields of at most 200 characters.
//   - digestOf: what an approval is bound to, a SHA-256 computed in the page
//     over everything the submit would send, unmasked and untruncated: the
//     FormData entries in order (files as name, size and type), the action,
//     method and enctype with the submitter's overrides, the submitter's
//     formaction, name and value, and every field of the form whether named
//     or not (value, checked, selected options, an editor's text). A control
//     outside any form is bound to the fields of its composer: the nearest
//     container holding a text field before it. Only the hash leaves the page.
//
// Each script starts with a /*mono:…*/ marker naming it.
const formLibJS = `
  const unique = (id) => id && document.querySelectorAll("#" + CSS.escape(id)).length === 1;
  const cssPath = (n) => {
    const parts = [];
    while (n && n.nodeType === 1 && n !== document.documentElement) {
      if (unique(n.id)) { parts.unshift("#" + CSS.escape(n.id)); break; }
      let i = 1, sib = n;
      while ((sib = sib.previousElementSibling)) if (sib.tagName === n.tagName) i++;
      parts.unshift(n.tagName.toLowerCase() + ":nth-of-type(" + i + ")");
      n = n.parentElement;
    }
    return parts.join(" > ");
  };
  const luhn = (d) => {
    let sum = 0;
    for (let i = d.length - 1, alt = false; i >= 0; i--, alt = !alt) {
      let n = d.charCodeAt(i) - 48;
      if (alt) { n *= 2; if (n > 9) n -= 9; }
      sum += n;
    }
    return sum % 10 === 0;
  };
  const sensitive = (el, type, value) => {
    if (type === "password" || type === "hidden") return true;
    const ac = String(el.getAttribute("autocomplete") || "").toLowerCase();
    if (/(^|\s)(cc-|current-password|new-password|one-time-code)/.test(ac)) return true;
    const named = ((el.name || "") + " " + (el.id || "")).toLowerCase();
    if (/card|cc[-_]?(num|number|exp|csc|cvv)|cvv|cvc|csc|iban|ssn|secret|token|passw|otp|(^|[^a-z])pin([^a-z]|$)/.test(named)) return true;
    const runs = String(value).match(/\d(?:[ -]?\d){12,18}/g) || [];
    return runs.some((run) => luhn(run.replace(/[ -]/g, "")));
  };
  const elementsOf = (form) => Array.from(Object.getOwnPropertyDescriptor(HTMLFormElement.prototype, "elements").get.call(form));
  const FIELDS = "input,textarea,select,[contenteditable]";
  const SKIP = ["submit", "button", "reset", "image", "fieldset", "object", "output"];
  const editable = (e) => !!e.isContentEditable && !/^(INPUT|TEXTAREA|SELECT)$/.test(e.tagName);
  // Every field of a form, named or not, in document order, then those
  // outside it that belong to it (form=). Through the prototype: a field
  // named "elements" or "action" shadows the form's own.
  const fieldsOf = (form) => {
    const out = Array.from(form.querySelectorAll(FIELDS));
    for (const e of elementsOf(form)) if (!out.includes(e)) out.push(e);
    return out;
  };
  // A digest reads the document, never what is rendered (innerText): a style
  // for :hover, :focus or :active, text-transform, generated content and
  // animations change what shows, not what is approved.
  const spaced = (s) => String(s == null ? "" : s).replace(/\s+/g, " ").trim();
  // domText is what an editor holds: its text, its images and its line and
  // block breaks, hidden parts too. An editor's own furniture is none of it,
  // since it comes and goes with the focus: zero-width characters, images
  // with neither a source nor a text, empty elements (a caret widget) and the
  // break kept at a block's end.
  const ZERO_WIDTH = /[\u200b\u2060\ufeff]/g;
  const domText = (root) => {
    const inside = (n) => {
      const parts = Array.from(n.childNodes, walk).filter(Boolean);
      while (parts.length && parts[parts.length - 1] === "<BR>") parts.pop();
      return parts.join("");
    };
    const walk = (n) => {
      if (n.nodeType === 3) return String(n.nodeValue).replace(ZERO_WIDTH, "");
      if (n.nodeType !== 1 || n.tagName === "STYLE" || n.tagName === "SCRIPT") return "";
      if (n.tagName === "BR") return "<BR>";
      if (n.tagName === "IMG") {
        const src = n.getAttribute("src") || n.getAttribute("srcset") || "", alt = n.getAttribute("alt") || "";
        return src || alt ? "<IMG " + src + " " + alt + ">" : "";
      }
      const body = inside(n);
      if (!body) return "";
      return /^(P|DIV|LI|UL|OL|H[1-6]|PRE|BLOCKQUOTE|TABLE|TR|HR)$/.test(n.tagName) ? "<" + n.tagName + ">" + body : body;
    };
    return inside(root);
  };
  // stateOf is what a field holds, for the digest.
  const stateOf = (e) => [e.tagName, String(e.type || ""), e.name || "", e.id || "",
    editable(e) ? domText(e) : e.tagName === "SELECT" ? "" : String(e.value == null ? "" : e.value),
    !!e.checked, e.tagName === "SELECT" ? Array.from(e.selectedOptions || []).map((o) => o.value) : null];
  const summarize = (form) => {
    if (!form) return { action: "", method: "", fields: [] };
    const fields = [];
    let n = 0;
    for (const f of fieldsOf(form)) {
      n++;
      const ce = editable(f);
      const ftype = ce ? "contenteditable" : (f.type || f.tagName || "").toLowerCase();
      if (SKIP.includes(ftype) || (ftype === "radio" && !f.checked)) continue;
      if (fields.length >= 60) break;
      let label = f.labels && f.labels[0] ? f.labels[0].innerText : (f.getAttribute("aria-label") || f.placeholder || "");
      label = String(label || "").trim().slice(0, 80);
      let value;
      if (ce) value = String(f.innerText || "");
      else if (ftype === "checkbox" || ftype === "radio") value = f.checked ? (f.value || "on") : "";
      else if (ftype === "file") value = Array.from(f.files || []).map((x) => x.name).join(", ");
      else if (f.tagName === "SELECT") value = Array.from(f.selectedOptions).map((o) => o.text).join(", ");
      else value = String(f.value || "");
      if (value && sensitive(f, ftype, value)) value = "•••";
      if (value.length > 200) value = value.slice(0, 200) + "…";
      // A field with no name is shown by its label, else its position.
      fields.push({ name: f.name || f.id || label || "field " + n, type: ftype, label, value });
    }
    return { action: new URL(form.getAttribute("action") || "", location.href).href,
             method: (form.getAttribute("method") || "get").toLowerCase(), fields, selector: cssPath(form) };
  };
  const sha256 = (s) => {
    const b = [];
    for (const ch of s) {
      const c = ch.codePointAt(0);
      if (c < 0x80) b.push(c);
      else if (c < 0x800) b.push(0xc0 | (c >> 6), 0x80 | (c & 63));
      else if (c < 0x10000) b.push(0xe0 | (c >> 12), 0x80 | ((c >> 6) & 63), 0x80 | (c & 63));
      else b.push(0xf0 | (c >> 18), 0x80 | ((c >> 12) & 63), 0x80 | ((c >> 6) & 63), 0x80 | (c & 63));
    }
    const K = [0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5, 0x3956c25b, 0x59f111f1, 0x923f82a4, 0xab1c5ed5,
      0xd807aa98, 0x12835b01, 0x243185be, 0x550c7dc3, 0x72be5d74, 0x80deb1fe, 0x9bdc06a7, 0xc19bf174,
      0xe49b69c1, 0xefbe4786, 0x0fc19dc6, 0x240ca1cc, 0x2de92c6f, 0x4a7484aa, 0x5cb0a9dc, 0x76f988da,
      0x983e5152, 0xa831c66d, 0xb00327c8, 0xbf597fc7, 0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967,
      0x27b70a85, 0x2e1b2138, 0x4d2c6dfc, 0x53380d13, 0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85,
      0xa2bfe8a1, 0xa81a664b, 0xc24b8b70, 0xc76c51a3, 0xd192e819, 0xd6990624, 0xf40e3585, 0x106aa070,
      0x19a4c116, 0x1e376c08, 0x2748774c, 0x34b0bcb5, 0x391c0cb3, 0x4ed8aa4a, 0x5b9cca4f, 0x682e6ff3,
      0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208, 0x90befffa, 0xa4506ceb, 0xbef9a3f7, 0xc67178f2];
    const H = [0x6a09e667, 0xbb67ae85, 0x3c6ef372, 0xa54ff53a, 0x510e527f, 0x9b05688c, 0x1f83d9ab, 0x5be0cd19];
    const n = b.length;
    b.push(0x80);
    while (b.length % 64 !== 56) b.push(0);
    for (let i = 7; i >= 0; i--) b.push(Math.floor((n * 8) / Math.pow(2, i * 8)) & 255);
    const r = (x, k) => (x >>> k) | (x << (32 - k));
    const w = new Array(64);
    for (let o = 0; o < b.length; o += 64) {
      for (let i = 0; i < 16; i++) w[i] = (b[o + 4 * i] << 24) | (b[o + 4 * i + 1] << 16) | (b[o + 4 * i + 2] << 8) | b[o + 4 * i + 3];
      for (let i = 16; i < 64; i++) {
        const s0 = r(w[i - 15], 7) ^ r(w[i - 15], 18) ^ (w[i - 15] >>> 3);
        const s1 = r(w[i - 2], 17) ^ r(w[i - 2], 19) ^ (w[i - 2] >>> 10);
        w[i] = (w[i - 16] + s0 + w[i - 7] + s1) | 0;
      }
      let a = H[0], bb = H[1], c = H[2], d = H[3], e = H[4], f = H[5], g = H[6], h = H[7];
      for (let i = 0; i < 64; i++) {
        const t1 = (h + (r(e, 6) ^ r(e, 11) ^ r(e, 25)) + ((e & f) ^ (~e & g)) + K[i] + w[i]) | 0;
        const t2 = ((r(a, 2) ^ r(a, 13) ^ r(a, 22)) + ((a & bb) ^ (a & c) ^ (bb & c))) | 0;
        h = g; g = f; f = e; e = (d + t1) | 0; d = c; c = bb; bb = a; a = (t1 + t2) | 0;
      }
      H[0] = (H[0] + a) | 0; H[1] = (H[1] + bb) | 0; H[2] = (H[2] + c) | 0; H[3] = (H[3] + d) | 0;
      H[4] = (H[4] + e) | 0; H[5] = (H[5] + f) | 0; H[6] = (H[6] + g) | 0; H[7] = (H[7] + h) | 0;
    }
    return H.map((x) => ("00000000" + (x >>> 0).toString(16)).slice(-8)).join("");
  };
  const ctlOf = (el) => (el ? el.closest("button,input,a,[role=button]") || el : null);
  // A text field, the kind a control outside a form posts.
  const texty = (e) => e.tagName === "TEXTAREA" || editable(e) ||
    (e.tagName === "INPUT" && /^(text|search|email|url|tel|number|password|)$/i.test(e.type || ""));
  const digestOf = (form, ctl) => {
    const attr = (el, a) => (el && el.getAttribute(a)) || "";
    // What names the control: relabelled, it is another one. Its text (hidden
    // parts too), aria-label and aria-labelledby, image names, and the title
    // of one that says nothing else (tooltip scripts move a title aside).
    const labelOf = (el) => {
      const text = spaced(el.textContent), aria = attr(el, "aria-label");
      const by = attr(el, "aria-labelledby").split(/\s+/).map((id) => (id ? document.getElementById(id) : null))
        .filter(Boolean).map((n) => spaced(n.textContent));
      const alts = Array.from(el.querySelectorAll("img[alt]"), (i) => i.getAttribute("alt"));
      const said = text || aria || by.length || alts.length || el.value;
      const title = said ? "" : attr(el, "title") || attr(el, "data-original-title") || attr(el, "data-bs-original-title");
      return [text, aria, attr(el, "alt"), by, alts, title];
    };
    if (form) {
      const sub = ctl && ctl.form === form && /^(submit|image)$/i.test(ctl.type || "") ? ctl : null;
      let fd;
      try { fd = sub ? new FormData(form, sub) : new FormData(form); } catch (e) { fd = new FormData(form); }
      const entries = [];
      for (const [k, v] of fd.entries()) entries.push([k, typeof v === "string" ? v : { file: v.name, size: v.size, type: v.type }]);
      return sha256(JSON.stringify({
        action: new URL(attr(sub, "formaction") || attr(form, "action") || "", location.href).href,
        method: (attr(sub, "formmethod") || attr(form, "method") || "get").toLowerCase(),
        enctype: (attr(sub, "formenctype") || attr(form, "enctype") || "").toLowerCase(),
        submitter: ctl ? [attr(ctl, "formaction"), ctl.name || "", typeof ctl.value === "string" ? ctl.value : "", labelOf(ctl)] : null,
        entries,
        // Also the fields FormData leaves out: nameless inputs a script
        // reads (React), rich-text editors, unchecked boxes.
        fields: fieldsOf(form).map(stateOf),
      }));
    }
    // No form: the fields of the nearest container that holds a text field
    // before the control (its composer), not merely the nearest with any field.
    let box = ctl ? ctl.parentElement : null;
    const holds = (b) => Array.from(b.querySelectorAll(FIELDS)).some((e) => texty(e) && (e.compareDocumentPosition(ctl) & 4));
    while (box && box !== document.body && !holds(box)) box = box.parentElement;
    return sha256(JSON.stringify({
      control: ctl ? [ctl.tagName, ctl.name || "", typeof ctl.value === "string" ? ctl.value : "", labelOf(ctl)] : null,
      fields: box ? Array.from(box.querySelectorAll(FIELDS)).map(stateOf) : [],
    }));
  };
`

// probeSubmitJS answers ProbeSubmit for the control at __MONO_SUB__.
var probeSubmitJS = `/*mono:probe*/(() => {` + formLibJS + holdWordsJS + `
  const el = document.querySelector(__MONO_SUB__);
  if (!el) return { found: false, submit: false, form: summarize(null) };
  const ctl = ctlOf(el);
  const form = ctl.form || ctl.closest("form");
  const tag = ctl.tagName;
  const type = (ctl.getAttribute("type") || "").toLowerCase();
  const label = [ctl.innerText || "", typeof ctl.value === "string" ? ctl.value : "", ctl.getAttribute("aria-label") || ""].join(" ").trim();
  // Each name the control has is judged on its own too: its text, value,
  // title (all an icon button may say), aria names and alt; those of the icons
  // and images inside it; and those of the wrappers around a bare icon.
  const names = [label, ctl.innerText, typeof ctl.value === "string" ? ctl.value : ""];
  const named = (e) => {
    names.push(e.getAttribute("title"), e.getAttribute("aria-label"), e.getAttribute("alt"));
    for (const id of (e.getAttribute("aria-labelledby") || "").split(/\s+/)) {
      const by = id ? document.getElementById(id) : null;
      if (by) names.push(by.textContent);
    }
  };
  named(ctl);
  if (ctl.matches("button,a,input,[role=button]") || !spaced(ctl.textContent)) {
    for (const e of ctl.querySelectorAll("img,svg,[title],[aria-label]")) named(e);
    for (const t of ctl.querySelectorAll("svg title")) names.push(t.textContent);
  }
  for (let n = ctl.parentElement, i = 0; n && i < 3 && !spaced(n.textContent); n = n.parentElement, i++) named(n);
  const says = names.some((v) => { const t = spaced(v); return !!t && t.length <= 80 && holdsWord(t); });
  let why = "";
  if ((tag === "INPUT" || tag === "BUTTON") && (type === "submit" || type === "image")) why = "type=submit";
  else if (tag === "BUTTON" && form) why = "a button inside a form";
  else if (says) why = "its text";
  const field = texty(ctl);
  return { found: true, submit: !!why, why, says, field, form: summarize(form) };
})()`

// holdJS reads what a held submit is bound to: the form at __MONO_FORM__ (none
// when "") with the submit control at __MONO_SUB__. found is false when a named
// form or control is gone.
const holdJS = `/*mono:hold*/(() => {` + formLibJS + `
  const form = __MONO_FORM__ ? document.querySelector(__MONO_FORM__) : null;
  const el = __MONO_SUB__ ? document.querySelector(__MONO_SUB__) : null;
  if ((__MONO_FORM__ && !(form instanceof HTMLFormElement)) || (__MONO_SUB__ && !el)) return { found: false, form: summarize(null), digest: "" };
  const ctl = ctlOf(el);
  return { found: true, form: summarize(form), digest: digestOf(form, ctl) };
})()`

// reactionLibJS fingerprints what a click could change on the page: its
// address, its text and the value or checked state of every field. Only
// compared for equality.
const reactionLibJS = `
  const fpOf = () => {
    let h = 5381;
    const add = (s) => { for (let i = 0; i < s.length; i++) h = ((h << 5) + h + s.charCodeAt(i)) | 0; };
    add(location.href);
    add(document.body ? document.body.innerText : "");
    for (const e of document.querySelectorAll("input,textarea,select,[contenteditable]")) {
      add(typeof e.value === "string" ? e.value : (e.textContent || ""));
      add(e.checked ? "1" : "0");
    }
    return h;
  };
  // readOf is how a replay went; prevented is whether the page cancelled the
  // form's submit event (null when none was seen).
  const readOf = (t) => ({ fired: t.state.fired, blocked: t.state.blocked, misdirected: t.state.misdirected,
    violated: t.state.violated, prevented: t.state.submit ? !!t.state.submit.defaultPrevented : null,
    changed: fpOf() !== t.fingerprint });`

// triggerJS repeats or readies a held submit only if what it would send
// still has the digest __MONO_EXPECT__ ("" checks nothing). A submit a
// script made (__MONO_HOW__) is made again here the same way: form.submit(),
// with no validation and no events, or requestSubmit(); a form with no submit
// control is requestSubmit()ed. A form the browser would not send (gone, a
// dialog's, invalid) is answered instead. For a control it scrolls the
// control into view (at once, never animated), checks nothing covers it, and
// answers where to click: the click itself is a trusted mouse event the
// caller sends (a page's handlers can ignore a script's el.click()).
//
// Capture listeners on window watch that mouse sequence. A trusted event for
// any other element is cancelled (the click is misdirected, nothing it does
// may count as the approved submit). A trusted pointer, mouse or click event
// on the control is cancelled when the digest differs, so the check is made
// in the very events that act, not only before them. verify() repeats the
// digest and the hit test on demand. The form's submit event (to see whether
// the page cancelled it) and a form-action policy violation are noted.
const triggerJS = `/*mono:trigger*/(() => {` + formLibJS + reactionLibJS + `
  const EXPECT = __MONO_EXPECT__;
  const HOW = __MONO_HOW__;
  const form = __MONO_FORM__ ? document.querySelector(__MONO_FORM__) : null;
  const el = __MONO_SUB__ ? document.querySelector(__MONO_SUB__) : null;
  if (__MONO_FORM__ && !(form instanceof HTMLFormElement)) return { missing: "the form" };
  if (__MONO_SUB__ && !el) return { missing: "the submit control" };
  const ctl = ctlOf(el);
  if (EXPECT && digestOf(form, ctl) !== EXPECT) return { changed: true };
  const has = (e, a) => !!e && e.getAttribute(a) != null;
  const refused = (by) => !has(form, "novalidate") && !has(by, "formnovalidate") &&
    elementsOf(form).some((e) => e.willValidate && e.validity && !e.validity.valid);
  const state = { fired: false, blocked: false, misdirected: false, violated: false, submit: null };
  const onSubmit = (e) => { if (e.target === form) state.submit = e; };
  const onPolicy = (e) => { if (/^form-action/.test(e.effectiveDirective || e.violatedDirective || "")) state.violated = true; };
  const watch = [["submit", onSubmit], ["securitypolicyviolation", onPolicy]];
  const listen = () => { for (const [t, f] of watch) window.addEventListener(t, f, true); };
  const unlisten = () => { for (const [t, f] of watch) window.removeEventListener(t, f, true); };
  if (HOW === "submit" || HOW === "requestSubmit" || !el) {
    if (!form || form.isConnected === false) return { missing: "the form" };
    const method = (ctl && ctl.getAttribute("formmethod")) || form.getAttribute("method") || "";
    if (method.toLowerCase() === "dialog") return { dialog: true };
    if (HOW !== "submit" && refused(ctl)) return { invalid: true };
    listen();
    window.__monoTrigger = { state, drop: unlisten, fingerprint: fpOf() };
    // Through the prototype: a field named "submit" shadows the form's own.
    const proto = HTMLFormElement.prototype;
    if (HOW === "submit") proto.submit.call(form);
    else if (ctl) proto.requestSubmit.call(form, ctl);
    else proto.requestSubmit.call(form);
    return { ok: true };
  }
  if (ctl.disabled || (ctl.matches && ctl.matches(":disabled")) || ctl.getAttribute("aria-disabled") === "true") return { disabled: true };
  if (form && ctl.form === form && /^(submit|image)$/i.test(ctl.type || "") && refused(ctl)) return { invalid: true };
  // The press moves the focus to the control. It moves here first, so that
  // what the page changes as the focus leaves (an editor's blur) is seen
  // before anything is pressed.
  const had = document.activeElement;
  const leaving = !!had && had !== document.body && had !== ctl && !ctl.contains(had);
  if (leaving) {
    ctl.focus({ preventScroll: true });
    if (document.activeElement === had) had.blur();
  }
  let x = 0, y = 0;
  const aim = () => {
    ctl.scrollIntoView({ block: "center", inline: "center", behavior: "instant" });
    const r = ctl.getBoundingClientRect();
    x = Math.round(r.left + r.width / 2);
    y = Math.round(r.top + r.height / 2);
  };
  const covered = () => { const top = document.elementFromPoint(x, y); return !top || !(ctl === top || ctl.contains(top)); };
  aim();
  // A toolbar shown only while its editor has the focus (which its own press
  // keeps): the focus goes back.
  if (covered() && leaving) { had.focus({ preventScroll: true }); aim(); }
  if (covered()) return { covered: true };
  if (EXPECT && digestOf(form, ctl) !== EXPECT) return { changed: true };
  const types = ["pointerdown", "mousedown", "pointerup", "mouseup", "click"];
  const stop = (e) => { e.preventDefault(); e.stopImmediatePropagation(); };
  // The watch ends by itself, so a run that dies leaves no page that
  // swallows its user's clicks: when the click arrives, when the page is
  // left, or after a few seconds.
  const release = () => { for (const t of types) window.removeEventListener(t, on, true); };
  const drop = () => { clearTimeout(timer); release(); unlisten(); window.removeEventListener("pagehide", drop, true); };
  const on = (e) => {
    if (!e.isTrusted) return;
    if (!(ctl === e.target || ctl.contains(e.target))) { state.misdirected = true; stop(e); return; }
    if (EXPECT && digestOf(form, ctl) !== EXPECT) { state.blocked = true; stop(e); return; }
    // The submit event follows the click: its listener stays.
    if (e.type === "click") { state.fired = true; release(); }
  };
  for (const t of types) window.addEventListener(t, on, true);
  listen();
  window.addEventListener("pagehide", drop, true);
  const timer = setTimeout(drop, 5000);
  const verify = () => {
    if (EXPECT && digestOf(form, ctl) !== EXPECT) return { changed: true };
    if (covered()) return { covered: true };
    return { ok: true };
  };
  window.__monoTrigger = { state, drop, verify, fingerprint: fpOf() };
  return { ok: true, click: true, x, y };
})()`

// recheckJS runs right before the mouse is pressed, in the world triggerJS
// ran in: the digest and the hit test once more (the move may have opened a
// menu or shifted the page), and the baseline the page's reaction is read
// against.
const recheckJS = `/*mono:recheck*/(() => {` + reactionLibJS + `
  const t = window.__monoTrigger;
  if (!t) return { gone: true };
  const v = t.verify();
  if (v.ok) t.fingerprint = fpOf();
  return v;
})()`

// peekJS reads how the click is going without ending the watch: whether it
// reached the control, whether a check stopped it or it landed elsewhere, and
// whether the page changed.
const peekJS = `/*mono:peek*/(() => {` + reactionLibJS + `
  const t = window.__monoTrigger;
  if (!t) return { gone: true };
  return readOf(t);
})()`

// collectJS ends the watch (removes the listeners) and reads the same.
const collectJS = `/*mono:collect*/(() => {` + reactionLibJS + `
  const t = window.__monoTrigger;
  if (!t) return { gone: true };
  t.drop();
  delete window.__monoTrigger;
  return readOf(t);
})()`

// triggerScript is triggerJS for the held submit f.
func triggerScript(f FormSummary, expect string) string {
	how, _ := json.Marshal(f.How)
	return pageScript(strings.Replace(triggerJS, "__MONO_HOW__", string(how), 1), f.Selector, f.Submitter, expect)
}

// pageScript fills a script's __MONO_FORM__, __MONO_SUB__ and
// __MONO_EXPECT__ with JSON strings, in one pass (a value is never scanned
// for placeholders).
func pageScript(js, form, sub, expect string) string {
	enc := func(v string) string { b, _ := json.Marshal(v); return string(b) }
	return strings.NewReplacer("__MONO_FORM__", enc(form), "__MONO_SUB__", enc(sub), "__MONO_EXPECT__", enc(expect)).Replace(js)
}
