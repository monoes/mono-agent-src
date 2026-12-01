  // read.js: `browser text|html|attr|count`. Runs after formLibJS and mask.js.
  // Its arguments are {mode, selector, all, limit, max, name}. Only visible
  // elements are matched.
  const A = __MONO_ARGS__;
  const refused = refusal(A.selector);
  if (refused) return { badSelector: refused };
  let matched;
  try { matched = Array.from(document.querySelectorAll(A.selector)); } catch (e) { return { badSelector: String(e.message || e) }; }
  matched = matched.filter((e) => !insideSecret(e));
  const visible = matched.filter((e) => shown(e) || (e === document.body && !!e));
  const out = { url: location.href, title: maskCards(document.title).slice(0, 300), matches: visible.length,
    hidden: matched.length > 0 && visible.length === 0, items: [], truncated: false };
  if (A.mode === "count") return out;
  const picked = visible.slice(0, A.all ? A.limit : 1);
  if (picked.length < visible.length && A.all) out.truncated = true;

  // The attributes html and attr hand out. Everything else (data-*, event
  // handlers, nonces, integrity hashes) can carry what a person never sees.
  const URL_ATTRS = new Set(["href", "src", "action", "formaction"]);
  const KEPT = new Set(["id", "class", "role", "name", "type", "for", "href", "src", "alt", "title", "placeholder", "value",
    "checked", "selected", "disabled", "readonly", "required", "multiple", "method", "action", "formaction", "target", "rel",
    "colspan", "rowspan", "scope", "headers", "datetime", "lang", "dir", "tabindex", "contenteditable", "open", "autocomplete",
    "maxlength", "minlength", "min", "max", "step", "pattern", "accept", "label", "data-testid", "data-test", "data-test-id",
    "data-qa", "data-cy"]);
  const kept = (name) => KEPT.has(name) || /^aria-[a-z]+$/.test(name);
  // attrOf is one attribute of e as it may be handed out, null when e has none.
  const attrOf = (e, name) => {
    const field = FIELD.has(e.tagName);
    if (name === "value" && field && !["checkbox", "radio", "submit", "button", "reset", "image"].includes(typeOf(e))) return fieldValue(e);
    if (name === "checked" && (e.type === "checkbox" || e.type === "radio")) return e.checked ? "true" : null;
    if (name === "selected" && e.tagName === "OPTION") {
      const list = e.closest("select");
      return list && secretField(list, "select-one", e.value) ? null : e.selected ? "true" : null;
    }
    const raw = e.getAttribute(name);
    if (raw === null) return null;
    if (name === "value" && secretField(e, typeOf(e), raw)) return raw ? MASK : "";
    if (URL_ATTRS.has(name)) {
      try { return new URL(raw, document.baseURI).href.slice(0, 8192); } catch (err) { return ""; }
    }
    return maskCards(raw).slice(0, 500);
  };

  if (A.mode === "attr") {
    if (!kept(A.name)) return { notReadable: true, readable: Array.from(KEPT).sort().concat("aria-*") };
    out.items = picked.map((e) => attrOf(e, A.name));
    return out;
  }

  let left = A.max;
  if (A.mode === "text") {
    for (const e of picked) {
      if (left <= 0) { out.truncated = true; break; }
      const r = textOf(e, left, false);
      out.items.push(r.text);
      out.truncated = out.truncated || r.truncated;
      left -= r.text.length;
    }
    return out;
  }

  // html: a tree the CLI writes out; hidden elements and code are left out.
  let nodes = 0;
  const tree = (node) => {
    if (left <= 0 || nodes > (A.nodes || 5000)) { out.truncated = true; return null; }
    if (node.nodeType === 3) {
      const parent = node.parentElement || (node.getRootNode() || {}).host;
      const t = maskCards(node.textContent.replace(/\s+/g, " "));
      if (!t.trim() || !parent || !shown(parent)) return null;
      const cutText = t.slice(0, left);
      if (cutText.length < t.length) out.truncated = true;
      left -= cutText.length;
      return { x: cutText };
    }
    if (node.nodeType !== 1 || NO_TEXT.has(node.tagName) || (node.tagName === "INPUT" && node.type === "hidden")) return null;
    if (getComputedStyle(node).display === "none" && node.tagName !== "OPTION" && node.tagName !== "OPTGROUP") return null;
    nodes++;
    const tag = node.tagName.toLowerCase();
    const attrs = [];
    const names = new Set(node.getAttributeNames());
    if (FIELD.has(node.tagName) && tag === "input") names.add("value");
    if (node.type === "checkbox" || node.type === "radio" || tag === "option") names.add(tag === "option" ? "selected" : "checked");
    for (const name of names) {
      if (!kept(name)) continue;
      const v = attrOf(node, name);
      if (v === null) continue;
      attrs.push([name, v]);
      left -= name.length + Math.min(v.length, 200) + 4;
    }
    left -= tag.length * 2 + 5;
    const kids = [];
    if (tag === "textarea") {
      const v = fieldValue(node);
      if (v) kids.push({ x: v.slice(0, Math.max(0, left)) });
    } else if (secretEditor(node)) kids.push({ x: MASK });
    // A frame's content is not the page's; a secret list's choices are not told.
    else if (tag !== "svg" && tag !== "iframe" && tag !== "object" && tag !== "embed" &&
      !(tag === "select" && secretField(node, "select-one", node.value))) {
      for (const k of childNodesOf(node)) {
        if (left <= 0) { out.truncated = true; break; }
        const t = tree(k);
        if (t) kids.push(t);
      }
    }
    // An element a person cannot see stays only to hold ones they can.
    if (!shown(node) && !kids.length) return null;
    return { t: tag, a: attrs, c: kids };
  };
  out.items = picked.map((e) => tree(e)).filter(Boolean);
  return out;
