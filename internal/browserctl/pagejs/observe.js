  // observe.js: `browser observe`. Its argument is {max}. project gets the
  // snapshot internal/jevpick takes and answers the numbered elements, with no
  // value that may not leave the page.
  const A = __MONO_ARGS__;
  const cut = (s, n) => maskCards(String(s == null ? "" : s).replace(/\s+/g, " ").trim()).slice(0, n);
  const project = (state, nodes) => {
    const byNode = new Map();
    for (const a of state.actions) {
      if (!a.node) continue;
      if (!byNode.has(a.node)) byNode.set(a.node, []);
      byNode.get(a.node).push(a);
    }
    const elements = [];
    for (const [node, actions] of byNode) {
      const e = nodes.get(node);
      if (!e) continue;
      const kind = actions.some((a) => a.kind === "select") ? "select" : actions.some((a) => a.kind === "fill") ? "fill" : "click";
      const first = actions[0];
      const field = FIELD.has(e.tagName);
      const editor = !field && e.isContentEditable;
      const secret = field ? secretField(e, typeOf(e), String(e.value || "")) : editor && secretEditor(e);
      let label = String(first.label || "");
      if (kind === "select" && label.includes(" → ")) label = label.slice(0, label.indexOf(" → "));
      // The snapshot names a box with no label by its content, and a control by
      // what is inside it: neither may carry what a box holds.
      if (field || editor) label = nameOf(e) || first.role || "";
      else if (e.querySelector("input,textarea,select,[contenteditable]")) label = ownName(e) || first.role || "";
      const item = { kind, role: first.role || "", label: cut(label, 200), selector: cssPath(e), sig: signature(e) };
      if (kind === "select") {
        item.value = fieldValue(e).slice(0, 200);
        if (!secret) item.options = Array.from(e.options).filter((o) => !o.disabled).slice(0, 40).map((o) => cut(o.label, 80));
      } else if (field) {
        if (kind === "fill") item.value = fieldValue(e).slice(0, 500);
      } else if (editor) {
        item.value = secret ? MASK : cut(e.innerText, 500);
      }
      for (const k of ["checked", "selected", "expanded"]) if (first[k] != null) item[k] = String(first[k]);
      if (e.tagName === "A" && e.href) item.href = String(e.href).slice(0, 8192);
      elements.push(item);
    }
    const text = textOf(document.body, A.max, true);
    return { url: location.href, title: cut(document.title, 300), elements, text: text.text, textTruncated: text.truncated,
      scroll: state.scroll, omitted: state.omitted_actions };
  };
