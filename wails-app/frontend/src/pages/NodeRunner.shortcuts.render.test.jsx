// @vitest-environment jsdom
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import '@testing-library/jest-dom/vitest'
import '../i18n.js'
import { render, screen, cleanup, fireEvent, waitFor } from '@testing-library/react'

const WF = {
  id: 'w1',
  name: 'Flow',
  is_active: true,
  nodes: [
    { id: 'n1', node_type: 'core.noop', name: 'First', position_x: 10, position_y: 10, config: {} },
    { id: 'n2', node_type: 'core.noop', name: 'Second', position_x: 260, position_y: 10, config: {} },
  ],
  connections: [
    { id: 'e1', source_node_id: 'n1', source_handle: '0', target_node_id: 'n2', target_handle: '0' },
  ],
}

const saveWorkflowMock = vi.fn(async (req) => ({ ...req, id: req.id || 'wf_saved' }))
const getWorkflowMock = vi.fn(async () => WF)

vi.mock('../wailsjs/go/main/App', () => new Proxy({
  GetWorkflow: (...args) => getWorkflowMock(...args),
  SaveWorkflow: (...args) => saveWorkflowMock(...args),
  ListWorkflows: () => Promise.resolve([{ id: 'w1', name: 'Flow', node_count: 2 }]),
  GetVaultImages: () => Promise.resolve([]),
}, { get: (t, k) => (k in t ? t[k] : k === '__esModule' ? false : k === 'then' ? undefined : () => Promise.resolve(null)), has: () => true }))

vi.mock('../services/api.js', () => ({
  api: new Proxy({}, { get: () => () => Promise.resolve([]) }),
  notify: vi.fn(),
  reportRunFailure: vi.fn(),
  subscribeEvent: () => () => {},
}))

vi.mock('../components/ConfirmDialog.jsx', () => ({ confirm: () => Promise.resolve(true) }))

import NodeRunner from './NodeRunner.jsx'

beforeEach(() => {
  localStorage.clear()
  saveWorkflowMock.mockClear()
  getWorkflowMock.mockClear()
})
afterEach(() => { cleanup(); vi.clearAllMocks() })

describe('NodeRunner shortcuts, redo, drag-undo, fit-to-view, and JSON copy', () => {
  it('supports Redo via toolbar button, Ctrl+Shift+Z, and Ctrl+Y after Undo', async () => {
    const { container } = render(<NodeRunner onNavigate={() => {}} navData={{ workflowId: 'w1' }} />)
    await waitFor(() => expect(container.querySelector('[data-edge-hit="e1"]')).not.toBeNull())

    const undoBtn = screen.getByRole('button', { name: 'Undo' })
    const redoBtn = screen.getByRole('button', { name: 'Redo' })
    expect(undoBtn).toBeDisabled()
    expect(redoBtn).toBeDisabled()

    // Delete edge -> Undo -> Redo via Ctrl+Shift+Z -> Undo -> Redo via Ctrl+Y
    fireEvent.click(container.querySelector('[data-edge-hit="e1"]'))
    fireEvent.keyDown(window, { key: 'Delete' })
    expect(container.querySelector('[data-edge-id="e1"]')).toBeNull()
    expect(undoBtn).not.toBeDisabled()
    expect(redoBtn).toBeDisabled()

    fireEvent.keyDown(window, { key: 'z', ctrlKey: true })
    expect(container.querySelector('[data-edge-id="e1"]')).not.toBeNull()
    expect(redoBtn).not.toBeDisabled()

    fireEvent.keyDown(window, { key: 'z', ctrlKey: true, shiftKey: true })
    expect(container.querySelector('[data-edge-id="e1"]')).toBeNull()
    expect(redoBtn).toBeDisabled()

    fireEvent.click(undoBtn)
    expect(container.querySelector('[data-edge-id="e1"]')).not.toBeNull()

    fireEvent.keyDown(window, { key: 'y', ctrlKey: true })
    expect(container.querySelector('[data-edge-id="e1"]')).toBeNull()
  })

  it('saves on Ctrl+S for a saved workflow and opens SaveModal for an unsaved workflow', async () => {
    render(<NodeRunner onNavigate={() => {}} navData={{ workflowId: 'w1' }} />)
    await waitFor(() => expect(screen.getByText('First')).toBeInTheDocument())

    fireEvent.keyDown(window, { key: 's', ctrlKey: true })
    await waitFor(() => expect(saveWorkflowMock).toHaveBeenCalledTimes(1))

    cleanup()
    localStorage.clear()
    render(<NodeRunner onNavigate={() => {}} />)
    fireEvent.keyDown(window, { key: 's', metaKey: true })
    expect(screen.getByRole('dialog', { name: 'Save workflow' })).toBeInTheDocument()
  })

  it('closes the inspector and clears selection on Escape', async () => {
    const { container } = render(<NodeRunner onNavigate={() => {}} navData={{ workflowId: 'w1' }} />)
    await waitFor(() => expect(screen.getByText('First')).toBeInTheDocument())

    // Clicking a node selects it and opens the inspector.
    fireEvent.mouseDown(screen.getByText('First').parentElement.parentElement)
    expect(screen.getByRole('button', { name: 'Close inspector' })).toBeInTheDocument()

    fireEvent.keyDown(window, { key: 'Escape' })
    expect(screen.queryByRole('button', { name: 'Close inspector' })).toBeNull()

    // Also deselects an edge on Escape.
    fireEvent.click(container.querySelector('[data-edge-hit="e1"]'))
    expect(container.querySelector('[data-edge-id="e1"]')).toHaveAttribute('data-selected', 'true')
    fireEvent.keyDown(window, { key: 'Escape' })
    expect(container.querySelector('[data-edge-id="e1"]')).not.toHaveAttribute('data-selected')
  })

  it('marks canvas dirty and pushes undo snapshot when dragging a node', async () => {
    render(<NodeRunner onNavigate={() => {}} navData={{ workflowId: 'w1' }} />)
    await waitFor(() => expect(screen.getByText('First')).toBeInTheDocument())

    const undoBtn = screen.getByRole('button', { name: 'Undo' })
    expect(undoBtn).toBeDisabled()

    const header = screen.getByText('First').parentElement
    fireEvent.mouseDown(header, { clientX: 100, clientY: 100 })
    fireEvent.mouseMove(document, { clientX: 180, clientY: 150 })
    fireEvent.mouseUp(document, { clientX: 180, clientY: 150 })

    expect(undoBtn).not.toBeDisabled()
    expect(screen.getByText('UNSAVED')).toBeInTheDocument()
  })

  it('enables Fit to view when nodes exist and copies workflow JSON in JSON view', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })

    render(<NodeRunner onNavigate={() => {}} navData={{ workflowId: 'w1' }} />)
    await waitFor(() => expect(screen.getByText('First')).toBeInTheDocument())

    const fitBtn = screen.getByRole('button', { name: 'Fit to view' })
    expect(fitBtn).not.toBeDisabled()
    fireEvent.click(fitBtn)

    fireEvent.click(screen.getByRole('button', { name: 'Switch to JSON view' }))
    const copyBtn = screen.getByRole('button', { name: 'Copy JSON' })
    fireEvent.click(copyBtn)
    expect(writeText).toHaveBeenCalledTimes(1)
    expect(writeText.mock.calls[0][0]).toContain('"name": "Flow"')
    expect(screen.getByRole('button', { name: 'Copied' })).toBeInTheDocument()
  })
})
