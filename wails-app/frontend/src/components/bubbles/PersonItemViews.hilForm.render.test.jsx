// @vitest-environment jsdom
import React from 'react'
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import '@testing-library/jest-dom/vitest'
import '../../i18n.js'
import { render, screen, fireEvent, waitFor, cleanup } from '@testing-library/react'
import { PersonItemsProvider } from './PersonItemsContext.jsx'
import { PersonItemsInbox } from './PersonItemViews.jsx'
import { AskCard } from './AskCard.jsx'
import { api } from '../../services/api.js'

vi.mock('../../services/api.js', () => ({
  api: {
    steerBoss: vi.fn(),
  },
}))

beforeEach(() => vi.clearAllMocks())
afterEach(() => cleanup())

const wrap = (items) => ({
  items,
  loaded: true,
  refresh: vi.fn(),
  answer: vi.fn().mockResolvedValue({}),
  openAgent: vi.fn(),
})

describe('PausedAgentCard hil-form ergonomics and keyboard submit', () => {
  it('sets aria-pressed on interactive pills and submits hil-form on Ctrl+Enter', async () => {
    api.steerBoss.mockResolvedValue({})
    const msg = [
      'Please confirm before continuing.',
      '```hil-form',
      JSON.stringify({
        summary: 'Confirm launch details',
        questions: [
          { id: 'go', label: 'Proceed now?', type: 'boolean' },
          { id: 'env', label: 'Environment', type: 'choice', options: ['staging', 'prod'] },
        ],
      }),
      '```',
    ].join('\n')

    const item = {
      id: 1,
      kind: 'boss_paused',
      frontDeskConversationId: 'fd-1',
      lastMessage: msg,
    }

    render(
      <PersonItemsProvider value={wrap([item])}>
        <PersonItemsInbox />
      </PersonItemsProvider>
    )

    const yesBtn = screen.getByRole('button', { name: 'Yes' })
    const prodBtn = screen.getByRole('button', { name: 'prod' })
    expect(yesBtn).toHaveAttribute('aria-pressed', 'false')
    expect(prodBtn).toHaveAttribute('aria-pressed', 'false')

    fireEvent.click(yesBtn)
    fireEvent.click(prodBtn)
    expect(yesBtn).toHaveAttribute('aria-pressed', 'true')
    expect(prodBtn).toHaveAttribute('aria-pressed', 'true')

    const noteArea = screen.getByPlaceholderText(/Optional extra instructions/i)
    fireEvent.change(noteArea, { target: { value: 'Ship carefully' } })
    fireEvent.keyDown(noteArea, { key: 'Enter', ctrlKey: true })

    await waitFor(() => expect(api.steerBoss).toHaveBeenCalledTimes(1))
    expect(api.steerBoss).toHaveBeenCalledWith(
      'fd-1',
      expect.stringContaining('Proceed now?: Yes')
    )
    expect(api.steerBoss).toHaveBeenCalledWith(
      'fd-1',
      expect.stringContaining('Ship carefully')
    )
  })
})

describe('AskCard keyboard shortcuts', () => {
  it('approves a workflow HIL card on Cmd/Ctrl+Enter inside an editable field', () => {
    const onDecide = vi.fn()
    const ask = {
      id: 'hil-1',
      kind: 'hil',
      pending: true,
      workflowName: 'Outreach',
      nodeName: 'Draft',
      readonly: {},
      editable: { message: 'Initial' },
    }
    render(<AskCard ask={ask} onDecide={onDecide} />)

    const field = screen.getByDisplayValue('Initial')
    fireEvent.change(field, { target: { value: 'Updated' } })
    fireEvent.keyDown(field, { key: 'Enter', metaKey: true })

    expect(onDecide).toHaveBeenCalledWith(ask, true, { data: { message: 'Updated' } })
  })

  it('exits edit mode on Escape inside SendBody edit textarea', () => {
    const ask = {
      id: 'send-1',
      kind: 'send',
      pending: true,
      channel: 'email',
      text: 'Hello world',
      recipient: { name: 'Bob' },
    }
    render(<AskCard ask={ask} onDecide={vi.fn()} />)

    fireEvent.click(screen.getByTestId('ask-edit'))
    const editor = screen.getByTestId('ask-text-edit')
    fireEvent.keyDown(editor, { key: 'Escape' })
    expect(screen.queryByTestId('ask-text-edit')).toBeNull()
    expect(screen.getByTestId('ask-text')).toBeInTheDocument()
  })
})
