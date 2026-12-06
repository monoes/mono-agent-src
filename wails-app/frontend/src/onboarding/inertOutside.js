// Makes every child of the page body except keep inert and hidden from
// assistive tech, and keeps doing so for children added later (the app's
// overlays render straight on the body: the sidebar's profile list, chat
// previews, People's panels). Returns the undo, which removes only what was
// added here: an element that was already inert or aria-hidden keeps it.
export function inertOutside(keep) {
  const body = keep.ownerDocument.body
  const changed = new Map() // element -> the attributes added to it
  const mark = (el) => {
    if (el === keep || el.nodeType !== 1 || changed.has(el)) return
    const added = []
    if (!el.hasAttribute('inert')) { el.setAttribute('inert', ''); added.push('inert') }
    if (!el.hasAttribute('aria-hidden')) { el.setAttribute('aria-hidden', 'true'); added.push('aria-hidden') }
    changed.set(el, added)
  }
  for (const el of body.children) mark(el)
  const observer = new MutationObserver((records) => {
    for (const r of records) for (const el of r.addedNodes) if (el.parentNode === body) mark(el)
  })
  observer.observe(body, { childList: true })
  return () => {
    observer.disconnect()
    for (const [el, added] of changed) for (const name of added) el.removeAttribute(name)
    changed.clear()
  }
}
