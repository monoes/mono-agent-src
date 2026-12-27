// @vitest-environment jsdom
// gui-frontend-8: clicking a connection selects it instead of deleting it;
// Delete key or the small x button deletes it; Undo restores deleted edges/nodes.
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

vi.mock('../wailsjs/go/main/App', () => new Proxy({
  GetWorkflow: () => Promise.resolve(WF),
  ListWorkflows: () => Promise.resolve([{ id: 'w1', name: 'Flow', node_count: 2 }]),
}, { get: (t, k) => (k in t ? t[k] : k === '__esModule' ? false : k === 'then' ? undefined : () => Promise.resolve(null)), has: () => true }))

vi.mock('../services/api.js', () => ({
  api: new Proxy({}, { get: () => () => Promise.resolve([]) }),
  notify: vi.fn(),
  reportRunFailure: vi.fn(),
  subscribeEvent: () => () => {},
}))

vi.mock('../components/ConfirmDialog.jsx', () => ({ confirm: () => Promise.resolve(true) }))

import NodeRunner from './NodeRunner.jsx'

beforeEach(() => { localStorage.clear() })
afterEach(() => { cleanup(); vi.clearAllMocks() })

describe('NodeRunner edge selection and undo (gui-frontend-8)', () => {
  it('selects an edge on click, deletes via x button or Delete key, and restores via Undo', async () => {
    const { container } = render(<NodeRunner onNavigate={() => {}} navData={{ workflowId: 'w1' }} />)

    await waitFor(() => expect(container.querySelector('[data-edge-hit="e1"]')).not.toBeNull())

    // Clicking the edge selects it rather than deleting it.
    fireEvent.click(container.querySelector('[data-edge-hit="e1"]'))
    expect(container.querySelector('[data-edge-id="e1"]')).toHaveAttribute('data-selected', 'true')
    const delBtn = screen.getByRole('button', { name: 'Delete connection' })
    expect(delBtn).toBeInTheDocument()

    // Clicking the x button removes the edge.
    fireEvent.click(delBtn)
    expect(container.querySelector('[data-edge-id="e1"]')).toBeNull()

    // Undo button restores the removed edge.
    const undoBtn = screen.getByRole('button', { name: 'Undo' })
    expect(undoBtn).not.toBeDisabled()
    fireEvent.click(undoBtn)
    expect(container.querySelector('[data-edge-id="e1"]')).not.toBeNull()

    // Selecting the edge and pressing Delete removes it; Ctrl+Z restores it.
    fireEvent.click(container.querySelector('[data-edge-hit="e1"]'))
    fireEvent.keyDown(window, { key: 'Delete' })
    expect(container.querySelector('[data-edge-id="e1"]')).toBeNull()

    fireEvent.keyDown(window, { key: 'z', ctrlKey: true })
    expect(container.querySelector('[data-edge-id="e1"]')).not.toBeNull()
  })

  it('restores a deleted node and its connected edge on Undo', async () => {
    const { container } = render(<NodeRunner onNavigate={() => {}} navData={{ workflowId: 'w1' }} />)

    await waitFor(() => expect(screen.getByText('Second')).toBeInTheDocument())
    expect(container.querySelector('[data-edge-id="e1"]')).not.toBeNull()

    // Select node via mouseDown on the card body and delete with Delete key.
    fireEvent.mouseDown(screen.getByText('Second').parentElement.parentElement)
    fireEvent.keyDown(window, { key: 'Delete' })
    expect(screen.queryByText('Second')).toBeNull()
    expect(container.querySelector('[data-edge-id="e1"]')).toBeNull()

    // Ctrl+Z restores both the node and its edge.
    fireEvent.keyDown(window, { key: 'z', ctrlKey: true })
    expect(screen.getByText('Second')).toBeInTheDocument()
    expect(container.querySelector('[data-edge-id="e1"]')).not.toBeNull()
  })
})
