  // ref.js: how an element `browser observe` numbered is recognised again.
  // Runs after formLibJS and mask.js in an isolated world.
  const ownName = (e) => {
    const by = (e.getAttribute("aria-labelledby") || "").split(/\s+/)
      .map((id) => (id ? document.getElementById(id) : null)).filter(Boolean).map(wordsOf).join(" ");
    return (by || e.getAttribute("aria-label") || Array.from(e.labels || [], wordsOf).join(" ")).trim();
  };
  // nameOf never reads a field's or an editor's content: that changes as it is typed in.
  const nameOf = (e) => {
    let n = ownName(e);
    if (!n && !FIELD.has(e.tagName) && !e.isContentEditable) n = String(e.innerText || "").trim();
    if (!n && e.tagName === "INPUT" && /^(button|submit|reset|image)$/.test(typeOf(e))) n = e.value || e.getAttribute("alt") || "";
    if (!n) n = e.getAttribute("title") || e.getAttribute("placeholder") || e.getAttribute("name") || "";
    return n.replace(/\s+/g, " ").trim();
  };
  const signature = (e) => sha256(JSON.stringify([e.tagName, e.getAttribute("type") || "", e.getAttribute("role") || "",
    e.getAttribute("name") || "", e.id || "", e.getAttribute("href") || "", nameOf(e)]));
