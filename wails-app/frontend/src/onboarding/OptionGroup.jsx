// The radio group of the onboarding's option buttons (the shared .onb-opt
// convention: buttons with role radio and aria-checked, each with its own
// onClick). For the keyboard it behaves as a radio group: the arrow keys move
// to the next or previous option (wrapping), Home and End to the first and
// last, and only one option is in the tab order: the checked one, else the
// first. Moving selects by clicking the option, so its own onClick runs.
// With selectOnMove false the arrows move focus (and the tab stop) only, and
// Space or Enter picks: for a group whose pick moves on to the next part (the
// Browser step's list of browsers), where moving must not pick.
import { useLayoutEffect, useRef, useState } from 'react'

// The group's own enabled options, in the order they show.
function optionsOf(group) {
  if (!group) return []
  return [...group.querySelectorAll('[role="radio"]')].filter(o => !o.disabled && o.closest('[role="radiogroup"]') === group)
}

export default function OptionGroup({ selectOnMove = true, children, ...rest }) {
  const ref = useRef(null)
  const [focusAt, setFocusAt] = useState(-1) // selectOnMove off: the option the arrows moved to

  // The options carry no tabIndex of their own, so setting it here never
  // fights React; it runs after every render, when aria-checked may change.
  useLayoutEffect(() => {
    const opts = optionsOf(ref.current)
    let stop = opts.findIndex(o => o.getAttribute('aria-checked') === 'true')
    if (!selectOnMove && focusAt >= 0 && focusAt < opts.length) stop = focusAt
    if (stop < 0) stop = 0
    opts.forEach((o, k) => { o.tabIndex = k === stop ? 0 : -1 })
  })

  const onKeyDown = (e) => {
    if (e.altKey || e.ctrlKey || e.metaKey) return
    const opts = optionsOf(ref.current)
    const k = opts.indexOf(e.target.closest?.('[role="radio"]'))
    if (k < 0) return
    const n = opts.length
    let next
    switch (e.key) {
      case 'ArrowDown': case 'ArrowRight': next = (k + 1) % n; break
      case 'ArrowUp': case 'ArrowLeft': next = (k + n - 1) % n; break
      case 'Home': next = 0; break
      case 'End': next = n - 1; break
      default: return
    }
    e.preventDefault()
    opts[next].focus()
    if (selectOnMove) opts[next].click()
    else setFocusAt(next)
  }

  return <div ref={ref} role="radiogroup" {...rest} onKeyDown={onKeyDown}>{children}</div>
}
