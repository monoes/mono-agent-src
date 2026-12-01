  // target.js: what an agent's Enter, text or choice would land on, for the
  // approval it may need. Runs after formLibJS, mask.js and ref.js in an
  // isolated world. Its argument is {selector, wanted}; no selector: the element
  // with the focus.
  const A = __MONO_ARGS__;
  let el = null;
  if (A.selector) {
    try { el = document.querySelector(A.selector); } catch (e) { return { badSelector: String(e.message || e) }; }
  } else {
    el = document.activeElement;
    while (el && el.shadowRoot && el.shadowRoot.activeElement) el = el.shadowRoot.activeElement;
  }
  // The page itself, a frame and the inside of a shadow tree cannot be shown to
  // a person or found again.
  if (!el || el === document.body || el === document.documentElement || el.getRootNode() !== document ||
    /^(IFRAME|FRAME|OBJECT|EMBED)$/.test(el.tagName)) return { found: false };
  const field = FIELD.has(el.tagName);
  const editor = !field && el.isContentEditable;
  const content = field ? String(el.value) : editor ? String(el.innerText || "") : "";
  const secret = editor && secretEditor(el);
  const shownValue = field ? fieldValue(el) : editor ? (secret || insideSecret(el) ? MASK : maskCards(content)) : "";
  const kind = el.tagName === "SELECT" ? "select" : editor ? "editor" : el.tagName.toLowerCase();
  const clean = (v) => String(v == null ? "" : v).replace(/\s+/g, " ").trim();
  const choices = [];
  if (el.tagName === "SELECT") {
    const options = Array.from(el.options);
    for (const wanted of A.wanted || []) {
      const w = clean(wanted);
      // As content.js chooses: by value, else label, else label in any case.
      const o = options.find((x) => x.value === String(wanted)) || options.find((x) => clean(x.label || x.text) === w) ||
        options.find((x) => clean(x.label || x.text).toLowerCase() === w.toLowerCase());
      choices.push({ wanted: String(wanted), label: o ? clean(o.label || o.text) : "", value: o ? o.value : "" });
    }
  }
  return { found: true, selector: A.selector || cssPath(el), kind, label: maskCards(nameOf(el)).slice(0, 200),
    value: shownValue.slice(0, 2000), choices,
    // Bound by the document, not by what a style shows of it (domText).
    digest: sha256(JSON.stringify([signature(el), editor ? domText(el) : content, el.checked == null ? null : !!el.checked,
      el.form ? digestOf(el.form, null) : ""])) };
