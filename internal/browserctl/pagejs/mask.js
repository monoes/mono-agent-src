  // mask.js: what of a page an agent's read verbs may carry. Runs after
  // formLibJS (sensitive, luhn) in an isolated world. Password and hidden
  // values never leave the page; card-like and secret-looking fields and card
  // numbers are masked, as on the submit card and in the accessibility tree.
  const MASK = "•••";
  const NO_TEXT = new Set(["SCRIPT", "STYLE", "NOSCRIPT", "TEMPLATE", "HEAD", "META", "LINK", "TITLE", "BASE"]);
  const FIELD = new Set(["INPUT", "TEXTAREA", "SELECT"]);
  const maskCards = (s) => String(s == null ? "" : s).replace(/\d(?:[ -]?\d){12,18}/g,
    (run) => (luhn(run.replace(/[ -]/g, "")) ? MASK : run));
  // wordsOf is the text of a label: never the content of a box or list inside it.
  const wordsOf = (node) => {
    if (node.nodeType === 3) return node.textContent;
    if (node.nodeType !== 1 || NO_TEXT.has(node.tagName) || FIELD.has(node.tagName) || node.hasAttribute("contenteditable") ||
      insideSecret(node)) return "";
    return Array.from(node.childNodes, wordsOf).join("");
  };
  const labelText = (e) => [e.getAttribute("aria-label"), e.getAttribute("placeholder"), e.getAttribute("title"),
    ...Array.from(e.labels || [], wordsOf)].filter(Boolean).join(" ");
  // secretField: a field (or an editor) whose value is never handed out.
  const secretField = (e, type, value) => {
    if (sensitive(e, type, value)) return true;
    const style = getComputedStyle(e);
    if (style.webkitTextSecurity && style.webkitTextSecurity !== "none") return true;
    return /passw|passcode|secret|token|api[-_ ]?key|private[-_ ]?key|recovery|\bcvv\b|\bcvc\b|one[-_ ]?time|\botp\b/i
      .test(labelText(e) + " " + (e.getAttribute("name") || "") + " " + (e.id || ""));
  };
  // shown: whether a person could see the element (an option: its list).
  const shown = (e) => {
    if (!e || e.nodeType !== 1) return false;
    if (e.tagName === "OPTION" || e.tagName === "OPTGROUP") return shown(e.closest("select"));
    if (getComputedStyle(e).display === "contents") return shown(e.parentElement || (e.getRootNode() || {}).host);
    return e.checkVisibility({ checkOpacity: true, checkVisibilityCSS: true });
  };
  const typeOf = (e) => String(e.type || e.tagName || "").toLowerCase();
  // fieldValue is a field's current value as it may be handed out.
  const fieldValue = (e) => {
    const type = typeOf(e);
    if (type === "hidden") return "";
    let value;
    if (type === "file") value = Array.from(e.files || []).map((f) => f.name).join(", ");
    else if (e.tagName === "SELECT") value = Array.from(e.selectedOptions || []).map((o) => o.label).join(", ");
    else value = String(e.value == null ? "" : e.value);
    if (value && secretField(e, type, value)) return MASK;
    return maskCards(value);
  };
  // secretEditor: a rich-text box that holds a secret.
  const secretEditor = (e) => e.isContentEditable && e.hasAttribute("contenteditable") &&
    secretField(e, "contenteditable", String(e.innerText || ""));
  const above = (e) => e.parentElement || (e.getRootNode && e.getRootNode().host) || null;
  // insideSecret: whether e sits inside something secret: text in a secret
  // editor, a choice of a secret dropdown. Such an element is not read, counted
  // or waited for: even whether a selector matches it can tell the secret.
  const insideSecret = (e) => {
    for (let a = above(e); a; a = above(a)) {
      if (a.tagName === "SELECT" ? secretField(a, "select-one", a.value) : secretEditor(a)) return true;
    }
    return false;
  };
  // refusal is why a read verb does not take selector, "" when it does. A
  // [value…] attribute selector or :has() asks what a password or hidden field
  // holds without reading it. Judged on the browser's own rewriting of the
  // selector, so an escape or a comment hides neither.
  const refusal = (selector) => {
    let text;
    try {
      const sheet = new CSSStyleSheet();
      sheet.insertRule(selector + "{}");
      text = sheet.cssRules[0].selectorText;
    } catch (e) {
      text = "";
    }
    if (!text) return "the browser cannot read " + selector.slice(0, 200) + " as a selector";
    if (/\[\s*(?:(?:\*|[-\w]*)\|)?value(?![-\w])/i.test(text) || /:has\(/i.test(text)) {
      return "a [value] attribute selector or :has() can tell what a password or hidden field holds, so this command does not take it";
    }
    return "";
  };
  const childNodesOf = (e) => (e.shadowRoot ? [...e.shadowRoot.childNodes, ...e.childNodes] : e.childNodes);
  const inViewport = (r) => r.width > 0 && r.height > 0 && r.bottom > 0 && r.top < innerHeight && r.right > 0 && r.left < innerWidth;
  // textOf is the visible text under root, one line per block, at most max
  // characters; viewport keeps to what is on screen.
  const textOf = (root, max, viewport) => {
    if (FIELD.has(root.tagName)) {
      const v = shown(root) ? fieldValue(root) : "";
      return { text: v.slice(0, max), truncated: v.length > max };
    }
    let out = "";
    let nodes = 0;
    let cut = false;
    const brk = () => { if (out && !out.endsWith("\n")) out += "\n"; };
    const range = document.createRange();
    const visit = (node, pre) => {
      if (cut) return;
      if (++nodes > 60000 || out.length > max + 100) { cut = true; return; }
      if (node.nodeType === 3) {
        const parent = node.parentElement || (node.getRootNode() || {}).host;
        let t = node.textContent;
        if (!pre) t = t.replace(/\s+/g, " ");
        if (!t.trim()) { if (out && !/\s$/.test(out) && t) out += " "; return; }
        if (!parent || !shown(parent)) return;
        if (viewport) { range.selectNodeContents(node); if (!inViewport(range.getBoundingClientRect())) return; }
        if (!out || /\s$/.test(out)) t = t.replace(/^ /, "");
        out += t;
        return;
      }
      if (node.nodeType !== 1 || NO_TEXT.has(node.tagName) || FIELD.has(node.tagName)) return;
      if (node.tagName === "IFRAME" || node.tagName === "FRAME" || node.tagName.toLowerCase() === "svg") return;
      if (node.tagName === "BR") { out += "\n"; return; }
      if (secretEditor(node)) { out += MASK; return; }
      const style = getComputedStyle(node);
      if (style.display === "none") return;
      const block = !/^(inline|contents|ruby)/.test(style.display);
      if (block) brk(); else if (style.display === "table-cell") out += " ";
      for (const k of childNodesOf(node)) visit(k, pre || /^pre/.test(style.whiteSpace));
      if (block) brk();
    };
    visit(root, false);
    // A card number may be split across elements: mask the whole text.
    out = maskCards(out.replace(/[ \t]+\n/g, "\n").trim());
    return { text: out.slice(0, max), truncated: cut || out.length > max };
  };
