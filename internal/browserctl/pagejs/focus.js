  // focus.js: what has the focus, for `browser press`. Runs after formLibJS
  // (cssPath, summarize, elementsOf) in an isolated world. __MONO_SUB__ is the
  // selector the key was aimed at ("" none).
  const want = __MONO_SUB__ ? document.querySelector(__MONO_SUB__) : null;
  let el = document.activeElement;
  while (el && el.shadowRoot && el.shadowRoot.activeElement) el = el.shadowRoot.activeElement;
  const nothing = !el || el === document.body || el === document.documentElement;
  const onTarget = !__MONO_SUB__ || (!!want && !nothing && (want === el || want.contains(el)));
  if (nothing) return { kind: "none", onTarget };
  // Inside a shadow tree nothing here can be addressed by a selector.
  if (el.getRootNode() !== document) return { kind: "other", onTarget };

  const tag = el.tagName;
  const type = String(el.type || "").toLowerCase();
  const role = String(el.getAttribute("role") || "").toLowerCase();
  const buttonTypes = ["button", "submit", "reset", "image", "checkbox", "radio", "file", "color", "range"];
  const controlRoles = ["button", "link", "menuitem", "menuitemcheckbox", "menuitemradio", "option", "tab",
    "checkbox", "radio", "switch"];
  let kind = "other";
  let typable = false;
  if (tag === "IFRAME" || tag === "FRAME" || tag === "OBJECT" || tag === "EMBED") kind = "frame";
  else if (tag === "INPUT" && !buttonTypes.includes(type)) { kind = "field"; typable = !el.readOnly && !el.disabled; }
  else if (tag === "SELECT") { kind = "field"; typable = !el.disabled; }
  // A real key on one would open the machine's own chooser.
  else if (tag === "INPUT" && (type === "file" || type === "color")) kind = "other";
  else if (tag === "TEXTAREA") { kind = "multiline"; typable = !el.readOnly && !el.disabled; }
  else if (el.isContentEditable) { kind = "multiline"; typable = true; }
  else if (tag === "INPUT" || tag === "BUTTON" || tag === "SUMMARY" || (tag === "A" && el.hasAttribute("href")) ||
    controlRoles.includes(role)) kind = "control";

  const out = { kind, editable: typable, onTarget, path: cssPath(el), implicit: false };

  // Enter in a field (a checkbox and a radio too) submits its form without a
  // click: through the form's default button, or, with none, when the form has
  // at most one field that blocks that.
  const form = (tag === "INPUT" && !["button", "submit", "reset", "image", "file"].includes(type)) || tag === "SELECT" ? el.form : null;
  if (form) {
    const isSubmit = (b) => b.form === form && ((b.tagName === "BUTTON" && b.type === "submit") ||
      (b.tagName === "INPUT" && (b.type === "submit" || b.type === "image")));
    const button = Array.from(document.querySelectorAll("button,input")).find(isSubmit);
    const blocking = ["text", "search", "url", "tel", "email", "password", "date", "month", "week", "time",
      "datetime-local", "number"];
    const implicit = button ? !button.matches(":disabled")
      : elementsOf(form).filter((f) => f.tagName === "INPUT" && blocking.includes(f.type)).length <= 1;
    if (implicit) {
      out.implicit = true;
      out.form = summarize(form);
      out.form.submitter = button ? cssPath(button) : "";
    }
  }
  return out;
