// @vitest-environment jsdom
// A host mission card's Stop asks first; Cancel sends nothing. The same button
// on an agent's card decides nothing, so it is not asked about.
import { describe, expect, it, vi, afterEach } from 'vitest'
import { render, screen, fireEvent, act, cleanup } from '@testing-library/react'
import '../../i18n.js'

const { confirm } = vi.hoisted(() => ({ confirm: vi.fn() }))
vi.mock('../ConfirmDialog.jsx', () => ({ confirm }))

import { A2UISurface } from './A2UISurface.jsx'
import { applySurfaceEvent } from '../../lib/a2uiModel.js'
import { missionPlan } from './fixtures.js'

afterEach(() => { cleanup(); vi.clearAllMocks() })

// An agent may not use a host id: its copy of the card has an id of its own.
const card = provenance => {
  const id = provenance === 'system' ? 'mission-plan' : 'agent-plan'
  const payload = JSON.parse(JSON.stringify(missionPlan[0]).replaceAll('mission-plan', id))
  return applySurfaceEvent([], { ...payload, provenance }, 1)[0]
}
const stop = () => screen.getByRole('button', { name: 'Stop' })

describe('a mission card Stop', () => {
  it('is sent only once the person confirms', async () => {
    const onAction = vi.fn()
    render(<A2UISurface surface={card('system')} onAction={onAction} />)
    confirm.mockResolvedValueOnce(false)
    await act(async () => { fireEvent.click(stop()) })
    expect(confirm).toHaveBeenCalledTimes(1)
    expect(confirm.mock.calls[0][0]).toMatch(/Stop this mission/)
    expect(onAction).not.toHaveBeenCalled()
    confirm.mockResolvedValueOnce(true)
    await act(async () => { fireEvent.click(stop()) })
    expect(onAction).toHaveBeenCalledTimes(1)
    expect(onAction.mock.calls[0][0].action.name).toBe('mission.stop')
  })

  it('on an agent card is not asked about', async () => {
    const onAction = vi.fn()
    render(<A2UISurface surface={card('agent')} onAction={onAction} />)
    await act(async () => { fireEvent.click(stop()) })
    expect(confirm).not.toHaveBeenCalled()
    expect(onAction).toHaveBeenCalledTimes(1)
  })
})
