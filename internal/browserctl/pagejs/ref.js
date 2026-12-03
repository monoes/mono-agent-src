  // ref.js: how an element `browser observe` numbered is recognised again.
  // Runs after formLibJS and mask.js in an isolated world.
  const ownName = (e) => {
    const by = (e.getAttribute("aria-labelledby") || "").split(/\s+/)
      .map((id) => (id ? document.getElementById(id) : null)).filter(Boolean).map(wordsOf).join(" ");
    return (by || e.getAttribute("aria-label") || Array.from(e.labels || [], wordsOf).join(" ")).trim();
  };
  // nameOf never reads a field's or an editor's content, its own or one inside
  // it: that changes as it is typed in, and may be secret.
  const nameOf = (e) => {
    let n = ownName(e);
    if (!n && !FIELD.has(e.tagName) && !e.isContentEditable && !e.querySelector("input,textarea,select,[contenteditable]")) {
      n = String(e.innerText || "").trim() || ((e.querySelector("img[alt]") || {}).alt || "");
    }
    if (!n && e.tagName === "INPUT" && /^(button|submit|reset|image)$/.test(typeOf(e))) n = e.value || e.getAttribute("alt") || "";
    if (!n) n = e.getAttribute("title") || e.getAttribute("placeholder") || e.getAttribute("name") || "";
    return n.replace(/\s+/g, " ").trim();
  };
  // boundName is nameOf read from the document alone: :hover and the like
  // change what shows (innerText), and tooltip scripts move a title aside.
  const boundName = (e) => {
    let n = ownName(e);
    if (!n && !FIELD.has(e.tagName) && !e.isContentEditable && !e.querySelector("input,textarea,select,[contenteditable]")) {
      n = spaced(e.textContent) || ((e.querySelector("img[alt]") || {}).alt || "");
    }
    if (!n && e.tagName === "INPUT" && /^(button|submit|reset|image)$/.test(typeOf(e))) n = e.value || e.getAttribute("alt") || "";
    if (!n) n = e.getAttribute("title") || e.getAttribute("data-original-title") || e.getAttribute("data-bs-original-title") ||
      e.getAttribute("placeholder") || e.getAttribute("name") || "";
    return spaced(n);
  };
  const signature = (e) => sha256(JSON.stringify([e.tagName, e.getAttribute("type") || "", e.getAttribute("role") || "",
    e.getAttribute("name") || "", e.id || "", e.getAttribute("href") || "", boundName(e)]));
