// The desktop control step is part of the onboarding only when the state
// lists it, which it does only with the helper installed.
import { describe, it, expect } from 'vitest'
import { STEPS, stepsFor, statusesOf } from './steps.js'

const state = (ids) => ({ steps: ids.map((id) => ({ id, status: id === 'desktop' ? 'skipped' : 'todo' })) })
const without = STEPS.map((s) => s.id)

describe('the desktop step in the step list', () => {
  it('is absent without the helper', () => {
    expect(stepsFor('full', state(without)).map((s) => s.id)).toEqual(without)
    expect(stepsFor('full').map((s) => s.id)).toEqual(without)
    expect(statusesOf(state(without))).not.toHaveProperty('desktop')
  })

  it('comes after permissions, skippable, when the state lists it', () => {
    const s = state([...without, 'desktop'])
    const ids = stepsFor('full', s).map((x) => x.id)
    expect(ids[ids.indexOf('permissions') + 1]).toBe('desktop')
    expect(ids).toHaveLength(without.length + 1)
    expect(stepsFor('full', s).find((x) => x.id === 'desktop').skippable).toBe(true)
    expect(statusesOf(s).desktop).toBe('skipped')
  })

  it('is not part of a later profile’s setup', () => {
    expect(stepsFor('profile', state([...without, 'desktop'])).map((s) => s.id)).not.toContain('desktop')
  })
})
