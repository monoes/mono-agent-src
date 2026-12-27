// @vitest-environment jsdom
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import '@testing-library/jest-dom/vitest'
import '../i18n.js'
import { render, screen, cleanup, fireEvent, waitFor, act } from '@testing-library/react'

// The page's run and save paths (R21-06: a thrown run says why; R21-07: the
// save message timer is cleared). Every binding answers empty unless the test
// overrides it.
const h = vi.hoisted(() => ({
  notify: vi.fn(),
  save: vi.fn(),
  runWithInput: vi.fn(),
  detail: vi.fn(),
  handlers: {},
}))
const WF = {
  id: 'w1',
  name: 'Flow',
  description: 'my description',
  is_active: true,
  nodes: [
    { id: 'n1', node_type: 'core.noop', name: 'Noop', position_x: 10, position_y: 10, config: {}, disabled: false },
    { id: 'n2', node_type: 'core.noop', name: 'Disabled Step', position_x: 240, position_y: 10, config: {}, disabled: true },
  ],
  connections: [],
}
vi.mock('../wailsjs/go/main/App', () => new Proxy({
  GetWorkflow: () => Promise.resolve(WF),
  SaveWorkflow: (...a) => h.save(...a),
  SetWorkflowActive: () => Promise.resolve(),
}, { get: (t, k) => (k in t ? t[k] : k === '__esModule' ? false : k === 'then' ? undefined : () => Promise.resolve(null)), has: (t, k) => k in t || true }))
vi.mock('../services/api.js', () => ({
  api: new Proxy({ runWorkflowWithInput: (...a) => h.runWithInput(...a) }, {
    get: (t, k) => (k in t ? t[k] : k === 'getExecutionDetail' ? (...a) => h.detail(...a) : () => Promise.resolve([])),
  }),
  notify: (...a) => h.notify(...a),
  reportRunFailure: vi.fn(),
  subscribeEvent: (name, fn) => { h.handlers[name] = fn; return () => {} },
}))

import NodeRunner from './NodeRunner.jsx'

beforeEach(() => { localStorage.clear(); localStorage.setItem('nr2-last-wf-id', 'w1'); h.save.mockResolvedValue({ id: 'w1' }) })
afterEach(() => { cleanup(); vi.clearAllMocks(); vi.useRealTimers() })

describe('NodeRunner run and save', () => {
  it('a thrown run tells the user why and frees the Run button (R21-06)', async () => {
    h.runWithInput.mockRejectedValue(new Error('engine exploded'))
    render(<NodeRunner onNavigate={() => {}} navData={null} />)
    const run = await screen.findByTitle('Run all nodes')
    await waitFor(() => expect(run).toBeEnabled())
    fireEvent.click(run)
    await waitFor(() => expect(h.notify).toHaveBeenCalledWith('run workflow', 'engine exploded'))
    expect(await screen.findByTitle('Run all nodes')).toBeEnabled()
  })

  it('a second save inside 3s keeps its message: the first timer is cleared (R21-07)', async () => {
    render(<NodeRunner onNavigate={() => {}} navData={null} />)
    await screen.findByTitle('Run all nodes')
    vi.useFakeTimers()
    const save = async () => {
      fireEvent.click(screen.getByTitle('Save workflow'))
      await act(async () => {})
      fireEvent.click(screen.getByRole('button', { name: /^save$/i }))
      await act(async () => {})
    }
    await save()
    expect(screen.getByText('Saved')).toBeInTheDocument()
    await act(async () => { vi.advanceTimersByTime(2000) })
    await save()
    await act(async () => { vi.advanceTimersByTime(1500) }) // 3.5s after the first save
    expect(screen.getByText('Saved')).toBeInTheDocument()
    await act(async () => { vi.advanceTimersByTime(2000) })
    expect(screen.queryByText('Saved')).toBeNull()
  })

  it('a poll whose reads keep throwing gives up and says so (D-07)', async () => {
    h.runWithInput.mockResolvedValue({ ok: true })
    h.detail.mockRejectedValue(new Error('cli gone'))
    render(<NodeRunner onNavigate={() => {}} navData={null} />)
    const run = await screen.findByTitle('Run all nodes')
    await waitFor(() => expect(run).toBeEnabled())
    vi.useFakeTimers()
    fireEvent.click(run)
    await act(async () => {})
    await act(async () => { h.handlers['workflow:exec-started']({ execution_id: 'x1' }) })
    for (let i = 0; i < 6; i++) await act(async () => { vi.advanceTimersByTime(2000) })
    expect(h.notify).toHaveBeenCalledWith('run status', expect.stringContaining('Lost contact with run x1'))
    const calls = h.detail.mock.calls.length
    await act(async () => { vi.advanceTimersByTime(10000) })
    expect(h.detail.mock.calls.length).toBe(calls)
  })

  it('preserves description and node disabled flags across load-then-save and dims disabled nodes', async () => {
    render(<NodeRunner onNavigate={() => {}} navData={null} />)
    const disabledLabel = await screen.findByText('Disabled Step')
    const disabledCard = disabledLabel.closest('[data-disabled="true"]')
    expect(disabledCard).not.toBeNull()
    expect(disabledCard).toHaveStyle({ opacity: '0.48' })

    fireEvent.click(screen.getByTitle('Save workflow'))
    await act(async () => {})
    fireEvent.click(screen.getByRole('button', { name: /^save$/i }))
    await waitFor(() => expect(h.save).toHaveBeenCalledTimes(1))

    const payload = h.save.mock.calls[0][0]
    expect(payload.description).toBe('my description')
    const byId = Object.fromEntries(payload.nodes.map(n => [n.id, n]))
    expect(byId.n1.disabled).toBe(false)
    expect(byId.n2.disabled).toBe(true)
  })
})
