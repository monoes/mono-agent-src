// @vitest-environment jsdom
// The onboarding's option buttons (.onb-opt, role radio) as a radio group for
// the keyboard: arrows move and select, Home and End go to the ends, and only
// one option is in the tab order.
import React, { useState } from 'react'
import { describe, it, expect, vi, afterEach } from 'vitest'
import '@testing-library/jest-dom/vitest'
import { render, screen, fireEvent, cleanup } from '@testing-library/react'
import OptionGroup from './OptionGroup.jsx'

afterEach(cleanup)

function Group({ start = null, selectOnMove, onPick = () => {}, disabled = '' }) {
  const [chosen, setChosen] = useState(start)
  return (
    <OptionGroup className="onb-rows" aria-label="Choices" selectOnMove={selectOnMove}>
      {['a', 'b', 'c'].map(id => (
        <button key={id} type="button" role="radio" className="onb-opt" aria-checked={chosen === id} disabled={id === disabled}
          onClick={() => { setChosen(id); onPick(id) }}>
          {id.toUpperCase()}
        </button>
      ))}
    </OptionGroup>
  )
}
const opt = (name) => screen.getByRole('radio', { name })
const tabStops = () => screen.getAllByRole('radio').filter(o => o.tabIndex === 0).map(o => o.textContent)

describe('OptionGroup', () => {
  it('is a radio group whose checked option is the only tab stop', () => {
    render(<Group start="b" />)
    expect(screen.getByRole('radiogroup', { name: 'Choices' })).toHaveClass('onb-rows')
    expect(tabStops()).toEqual(['B'])
  })

  it('makes the first option the tab stop when none is checked', () => {
    render(<Group />)
    expect(tabStops()).toEqual(['A'])
  })

  it('arrow keys move, select and wrap; Home and End go to the ends', () => {
    render(<Group start="a" />)
    opt('A').focus()
    fireEvent.keyDown(opt('A'), { key: 'ArrowDown' })
    expect(opt('B')).toHaveFocus()
    expect(opt('B')).toHaveAttribute('aria-checked', 'true')
    expect(tabStops()).toEqual(['B'])
    fireEvent.keyDown(opt('B'), { key: 'ArrowRight' })
    expect(opt('C')).toHaveAttribute('aria-checked', 'true')
    fireEvent.keyDown(opt('C'), { key: 'ArrowDown' })
    expect(opt('A')).toHaveAttribute('aria-checked', 'true')
    fireEvent.keyDown(opt('A'), { key: 'ArrowUp' })
    expect(opt('C')).toHaveAttribute('aria-checked', 'true')
    fireEvent.keyDown(opt('C'), { key: 'Home' })
    expect(opt('A')).toHaveFocus()
    expect(opt('A')).toHaveAttribute('aria-checked', 'true')
    fireEvent.keyDown(opt('A'), { key: 'End' })
    expect(opt('C')).toHaveFocus()
    expect(opt('C')).toHaveAttribute('aria-checked', 'true')
    fireEvent.keyDown(opt('C'), { key: 'ArrowLeft' })
    expect(opt('B')).toHaveAttribute('aria-checked', 'true')
  })

  it('skips a disabled option and leaves other keys alone', () => {
    const onPick = vi.fn()
    render(<Group start="a" disabled="b" onPick={onPick} />)
    fireEvent.keyDown(opt('A'), { key: 'ArrowDown' })
    expect(opt('C')).toHaveAttribute('aria-checked', 'true')
    onPick.mockClear()
    fireEvent.keyDown(opt('C'), { key: 'x' })
    fireEvent.keyDown(opt('C'), { key: 'ArrowDown', altKey: true })
    expect(onPick).not.toHaveBeenCalled()
  })

  it('with selectOnMove off, arrows move focus and the tab stop only', () => {
    const onPick = vi.fn()
    render(<Group selectOnMove={false} onPick={onPick} />)
    opt('A').focus()
    fireEvent.keyDown(opt('A'), { key: 'ArrowDown' })
    expect(opt('B')).toHaveFocus()
    expect(opt('B')).toHaveAttribute('aria-checked', 'false')
    expect(tabStops()).toEqual(['B'])
    fireEvent.keyDown(opt('B'), { key: 'End' })
    expect(opt('C')).toHaveFocus()
    expect(tabStops()).toEqual(['C'])
    expect(onPick).not.toHaveBeenCalled()
  })
})
