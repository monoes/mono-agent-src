/**
 * MonoAgent Bridge — secrets out of an agent's capture
 *
 * What the agent's text and html reads keep out of their answers
 * (internal/browserctl/pagejs/mask.js and the submit gate's sensitive()) is
 * kept out of its captures too: card numbers, the content of secret editors
 * and the values of secret fields. This file is that rule for the capture's
 * content script, which cannot share code with them (a test compares the
 * patterns). Nothing on the page is changed: readable.js's snapshot, a copy,
 * leaves the secrets out, and the extracted text is masked once more for card
 * numbers split across elements.
 *
 * A person's capture does not use it.
 */

(function (root) {
  "use strict";

  const MASK = "•••";
  const AUTOCOMPLETE = /(^|\s)(cc-|current-password|new-password|one-time-code)/;
  const NAMED = /card|cc[-_]?(num|number|exp|csc|cvv)|cvv|cvc|csc|iban|ssn|secret|token|passw|otp|(^|[^a-z])pin([^a-z]|$)/;
  const LABELLED = /passw|passcode|secret|token|api[-_ ]?key|private[-_ ]?key|recovery|\bcvv\b|\bcvc\b|one[-_ ]?time|\botp\b/i;
  const CARD_RUNS = /\d(?:[ -]?\d){12,18}/g;
  const FIELDS = new Set(["INPUT", "TEXTAREA", "SELECT"]);

  const luhn = (d) => {
    let sum = 0;
    for (let i = d.length - 1, alt = false; i >= 0; i--, alt = !alt) {
      let n = d.charCodeAt(i) - 48;
      if (alt) {
        n *= 2;
        if (n > 9) n -= 9;
      }
      sum += n;
    }
    return sum % 10 === 0;
  };
  const text = (s) => String(s == null ? "" : s).replace(CARD_RUNS, (run) => (luhn(run.replace(/[ -]/g, "")) ? MASK : run));

  // What names a field: never the content of a box or list inside the label.
  const wordsOf = (node) => {
    if (node.nodeType === 3) return node.textContent;
    if (node.nodeType !== 1 || FIELDS.has(node.tagName) || node.hasAttribute("contenteditable")) return "";
    return Array.from(node.childNodes, wordsOf).join("");
  };
  const labelText = (e) => [e.getAttribute("aria-label"), e.getAttribute("placeholder"), e.getAttribute("title"),
    ...Array.from(e.labels || [], wordsOf)].filter(Boolean).join(" ");

  function secretField(e, type, value) {
    if (type === "password" || type === "hidden") return true;
    if (AUTOCOMPLETE.test(String(e.getAttribute("autocomplete") || "").toLowerCase())) return true;
    if (NAMED.test(`${e.getAttribute("name") || ""} ${e.id || ""}`.toLowerCase())) return true;
    if (text(value) !== String(value == null ? "" : value)) return true;
    const style = root.getComputedStyle(e);
    if (style.webkitTextSecurity && style.webkitTextSecurity !== "none") return true;
    return LABELLED.test(`${labelText(e)} ${e.getAttribute("name") || ""} ${e.id || ""}`);
  }

  /** secretElement says whether e is a secret editor or field, whose content is left out. */
  function secretElement(e) {
    if (!e || e.nodeType !== 1) return false;
    if (FIELDS.has(e.tagName)) return secretField(e, String(e.type || e.tagName).toLowerCase(), String(e.value || ""));
    return !!e.isContentEditable && e.hasAttribute("contenteditable") && secretField(e, "contenteditable", String(e.innerText || ""));
  }

  /** insideSecret says whether e is, or sits inside, something secret. */
  function insideSecret(e) {
    for (let a = e; a; a = a.parentElement || (a.getRootNode && a.getRootNode().host) || null) {
      if (secretElement(a)) return true;
    }
    return false;
  }

  /** touchesSecret says whether e is inside something secret, or holds something that is. */
  function touchesSecret(e) {
    return insideSecret(e) || Array.from(e.querySelectorAll("[contenteditable],input,textarea,select")).some(secretElement);
  }

  // A capture's own bookkeeping: addresses and digests, not the page's text.
  const KEPT = new Set(["url", "canonicalUrl", "contentHash", "capturedAt"]);

  /** deep masks every string of value but a capture's addresses and digest. */
  function deep(value) {
    if (typeof value === "string") return text(value);
    if (Array.isArray(value)) return value.map(deep);
    if (!value || typeof value !== "object") return value;
    const out = {};
    for (const [k, v] of Object.entries(value)) out[k] = KEPT.has(k) ? v : deep(v);
    return out;
  }

  root.MonoCaptureMask = { MASK, text, deep, secretElement, insideSecret, touchesSecret };
})(globalThis);
