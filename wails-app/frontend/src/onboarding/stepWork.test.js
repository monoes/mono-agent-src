// A step's work that goes on when setup closes: tracked calls while they
// are pending, and monomind turning on while its store says running.
import { describe, it, expect, vi, afterEach } from 'vitest'

const go = vi.hoisted(() => ({ InitializeMonomindProfile: vi.fn() }))
vi.mock('../wailsjs/go/main/App', () => go)
vi.mock('../services/api.js', () => ({ subscribeEvent: vi.fn(() => () => {}) }))

import { trackStepWork, stepWorkRunning } from './stepWork.js'
import { startMonomindInit, resetMonomindInit } from './monomindInit.js'

afterEach(() => { resetMonomindInit() })

describe('stepWorkRunning', () => {
  it('is true while a tracked call is pending, false once it settled either way', async () => {
    expect(stepWorkRunning()).toBe(false)
    let ok
    const a = trackStepWork(new Promise(r => { ok = r }))
    expect(stepWorkRunning()).toBe(true)
    ok('done')
    expect(await a).toBe('done')
    expect(stepWorkRunning()).toBe(false)
    await expect(trackStepWork(Promise.reject(new Error('no')))).rejects.toThrow('no')
    expect(stepWorkRunning()).toBe(false)
  })

  it('is true while monomind is being turned on', async () => {
    go.InitializeMonomindProfile.mockResolvedValue('{"ok":true}')
    await startMonomindInit(null, 'p1')
    expect(stepWorkRunning()).toBe(true)
    resetMonomindInit()
    expect(stepWorkRunning()).toBe(false)
  })
})
