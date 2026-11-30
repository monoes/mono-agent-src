  // wait.js: one look for `browser wait`. Its argument is {selector, text,
  // gone, any}; it answers what holds, among visible elements only.
  const A = __MONO_ARGS__;
  const visibleOne = (sel) => Array.from(document.querySelectorAll(sel)).some((e) => !insideSecret(e) && shown(e));
  for (const sel of [A.gone, A.selector, ...(A.any || [])]) {
    const refused = sel ? refusal(sel) : "";
    if (refused) return { badSelector: refused };
  }
  try {
    if (A.gone) return { ok: !visibleOne(A.gone), which: A.gone };
    if (A.any && A.any.length) {
      const which = A.any.find(visibleOne);
      return { ok: !!which, which: which || "" };
    }
    if (A.text) {
      const want = A.text.replace(/\s+/g, " ").trim();
      const roots = A.selector ? Array.from(document.querySelectorAll(A.selector)).filter((e) => !insideSecret(e) && shown(e)) : [document.body];
      const ok = roots.some((e) => !!e && textOf(e, 200000, false).text.replace(/\s+/g, " ").includes(want));
      return { ok, which: want };
    }
  } catch (e) {
    return { badSelector: String(e.message || e) };
  }
  // Quiet: the page has loaded and no request has finished for a while.
  performance.setResourceTimingBufferSize(100000);
  const last = performance.getEntriesByType("resource").reduce((t, e) => Math.max(t, e.responseEnd), 0);
  const nav = performance.getEntriesByType("navigation")[0];
  return { ok: document.readyState === "complete", quiet: performance.now() - Math.max(last, nav ? nav.loadEventEnd : 0) };
