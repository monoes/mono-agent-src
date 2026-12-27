// @vitest-environment jsdom
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import '@testing-library/jest-dom/vitest'
import '../i18n.js'
import { render, screen, cleanup, fireEvent, waitFor } from '@testing-library/react'

const h = vi.hoisted(() => ({
  getWorkflow: vi.fn(),
  saveWorkflow: vi.fn(),
  runWorkflowWithInput: vi.fn(),
  confirm: vi.fn(),
  notify: vi.fn(),
  listeners: new Map(),
}))

const W1 = {
  id: 'w1',
  name: 'First Flow',
  description: 'first desc',
  is_active: false,
  nodes: [{ id: 'n1', node_type: 'core.noop', name: 'Step One', position_x: 10, position_y: 10, config: {} }],
  connections: [],
}
const W2 = {
  id: 'w2',
  name: 'Second Flow',
  description: 'second desc',
  is_active: false,
  nodes: [{ id: 'n2', node_type: 'core.noop', name: 'Step Two', position_x: 10, position_y: 10, config: {} }],
  connections: [],
}

vi.mock('../wailsjs/go/main/App', () => new Proxy({
  GetWorkflow: (...a) => h.getWorkflow(...a),
  SaveWorkflow: (...a) => h.saveWorkflow(...a),
}, { get: (t, k) => (k in t ? t[k] : k === '__esModule' ? false : k === 'then' ? undefined : () => Promise.resolve(null)), has: (t, k) => k in t || true }))

vi.mock('../services/api.js', () => ({
  api: new Proxy({}, {
    get: (_t, k) => {
      if (k === 'getExecutionDetail') return () => Promise.resolve(null)
      if (k === 'runWorkflowWithInput') return (...a) => h.runWorkflowWithInput(...a)
      return () => Promise.resolve([])
    },
  }),
  notify: (...a) => h.notify(...a),
  reportRunFailure: vi.fn(),
  subscribeEvent: (name, cb) => {
    if (!h.listeners.has(name)) h.listeners.set(name, new Set())
    h.listeners.get(name).add(cb)
    return () => h.listeners.get(name)?.delete(cb)
  },
}))

vi.mock('../components/ConfirmDialog.jsx', () => ({
  confirm: (...a) => h.confirm(...a),
}))

import NodeRunner from './NodeRunner.jsx'

beforeEach(() => {
  localStorage.clear()
  localStorage.setItem('nr2-last-wf-id', 'w1')
  h.listeners.clear()
  h.getWorkflow.mockImplementation((id) => Promise.resolve(id === 'w2' ? W2 : W1))
  h.saveWorkflow.mockResolvedValue({ id: 'w1' })
  h.runWorkflowWithInput.mockResolvedValue({ ok: true })
  h.confirm.mockResolvedValue(false)
})
afterEach(() => {
  cleanup()
  vi.clearAllMocks()
})

describe('NodeRunner navData workflowId dirty guard', () => {
  it('asks before discarding unsaved edits when opening another workflow and keeps edits on cancel', async () => {
    const { rerender } = render(<NodeRunner onNavigate={() => {}} navData={null} />)
    await screen.findByText('Step One')

    // Mark canvas dirty by editing workflow name.
    const nameInput = screen.getByDisplayValue('First Flow')
    fireEvent.change(nameInput, { target: { value: 'First Flow Edited' } })
    h.getWorkflow.mockClear()

    // Navigate to w2; user cancels confirm.
    h.confirm.mockResolvedValueOnce(false)
    rerender(<NodeRunner onNavigate={() => {}} navData={{ workflowId: 'w2' }} />)
    await waitFor(() => expect(h.confirm).toHaveBeenCalledTimes(1))
    expect(h.getWorkflow).not.toHaveBeenCalled()
    expect(screen.getByDisplayValue('First Flow Edited')).toBeInTheDocument()

    // Navigate to w2 again; user confirms discard.
    h.confirm.mockResolvedValueOnce(true)
    rerender(<NodeRunner onNavigate={() => {}} navData={{ workflowId: 'w2' }} />)
    await waitFor(() => expect(h.confirm).toHaveBeenCalledTimes(2))
    await screen.findByText('Step Two')
    expect(screen.getByDisplayValue('Second Flow')).toBeInTheDocument()
  })

  it('keeps the current workflow without reloading or prompting when navData targets the same workflow', async () => {
    const { rerender } = render(<NodeRunner onNavigate={() => {}} navData={null} />)
    await screen.findByText('Step One')

    const nameInput = screen.getByDisplayValue('First Flow')
    fireEvent.change(nameInput, { target: { value: 'Unsaved Name' } })
    h.getWorkflow.mockClear()

    rerender(<NodeRunner onNavigate={() => {}} navData={{ workflowId: 'w1' }} />)
    await new Promise(r => setTimeout(r, 30))
    expect(h.confirm).not.toHaveBeenCalled()
    expect(h.getWorkflow).not.toHaveBeenCalled()
    expect(screen.getByDisplayValue('Unsaved Name')).toBeInTheDocument()

    // Explicit reload (e.g. after an applied fix) still reloads after confirming.
    h.confirm.mockResolvedValueOnce(true)
    rerender(<NodeRunner onNavigate={() => {}} navData={{ workflowId: 'w1', reload: true }} />)
    await waitFor(() => expect(h.confirm).toHaveBeenCalledTimes(1))
    await waitFor(() => expect(h.getWorkflow).toHaveBeenCalledWith('w1'))
    expect(screen.getByDisplayValue('First Flow')).toBeInTheDocument()
  })

  // gui-frontend-3: mounting with navData.workflowId must not let auto-restore
  // of localStorage's nr2-last-wf-id race and overwrite the clicked workflow.
  it('skips localStorage auto-restore when mounted with navData.workflowId', async () => {
    h.getWorkflow.mockImplementation((id) => {
      if (id === 'w1') return new Promise(resolve => setTimeout(() => resolve(W1), 60))
      return Promise.resolve(W2)
    })
    render(<NodeRunner onNavigate={() => {}} navData={{ workflowId: 'w2' }} />)
    await screen.findByText('Step Two')
    await new Promise(r => setTimeout(r, 90))
    expect(screen.getByDisplayValue('Second Flow')).toBeInTheDocument()
    expect(h.getWorkflow).toHaveBeenCalledWith('w2')
    expect(h.getWorkflow).not.toHaveBeenCalledWith('w1')
  })

  // gui-frontend-4: edits made while SaveWorkflow is in flight must keep the
  // canvas dirty after the save finishes.
  it('keeps isDirty true when edits happen while SaveWorkflow is in flight', async () => {
    let resolveSave
    h.saveWorkflow.mockImplementation(() => new Promise(r => { resolveSave = r }))
    const { rerender } = render(<NodeRunner onNavigate={() => {}} navData={null} />)
    await screen.findByText('Step One')

    // Edit name, start save (toolbar button opens SaveModal, modal Save calls SaveWorkflow),
    // then edit again before save resolves.
    const nameInput = screen.getByDisplayValue('First Flow')
    fireEvent.change(nameInput, { target: { value: 'First Save' } })
    fireEvent.click(screen.getByTitle(/save workflow/i))
    fireEvent.click(screen.getByRole('button', { name: /^save$/i }))
    await waitFor(() => expect(h.saveWorkflow).toHaveBeenCalledTimes(1))

    fireEvent.change(screen.getByDisplayValue('First Save'), { target: { value: 'Edited Mid-Save' } })
    resolveSave({ id: 'w1' })
    await new Promise(r => setTimeout(r, 30))

    // Navigating away must still warn because the mid-save edit is unsaved.
    h.confirm.mockResolvedValueOnce(false)
    rerender(<NodeRunner onNavigate={() => {}} navData={{ workflowId: 'w2' }} />)
    await waitFor(() => expect(h.confirm).toHaveBeenCalledTimes(1))
    expect(screen.getByDisplayValue('Edited Mid-Save')).toBeInTheDocument()
  })

  // gui-backend-4: a pre-start failure carries the CLI's stderr error in
  // workflow:complete and NodeRunner surfaces it in the toast.
  it('shows the CLI error from workflow:complete when a run fails before starting', async () => {
    h.getWorkflow.mockResolvedValue({ ...W1, is_active: true })
    h.runWorkflowWithInput.mockImplementation(async () => {
      setTimeout(() => {
        for (const cb of h.listeners.get('workflow:complete') || []) {
          cb({ workflow_id: 'w1', success: false, error: 'Error: unknown node type "bogus.node"' })
        }
      }, 10)
      return { ok: true }
    })

    render(<NodeRunner onNavigate={() => {}} navData={null} />)
    await screen.findByText('Step One')

    fireEvent.click(screen.getByRole('button', { name: /^run$/i }))
    await waitFor(() => {
      expect(h.notify).toHaveBeenCalledWith(
        expect.any(String),
        'Error: unknown node type "bogus.node"',
        undefined
      )
    })
  })
})
