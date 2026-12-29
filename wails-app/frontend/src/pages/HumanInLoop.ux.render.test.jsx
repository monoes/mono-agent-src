// @vitest-environment jsdom
import React from 'react'
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import '@testing-library/jest-dom/vitest'
import '../i18n.js'
import { render, screen, fireEvent, waitFor, cleanup } from '@testing-library/react'
import HumanInLoop from './HumanInLoop.jsx'
import * as WailsApp from '../wailsjs/go/main/App'
import { api } from '../services/api.js'

vi.mock('../wailsjs/go/main/App', () => ({
  GetHILItems: vi.fn(),
  ApproveHIL: vi.fn(),
  RejectHIL: vi.fn(),
  GetDraftPersonMessages: vi.fn(),
  SendDraftPersonMessage: vi.fn(),
  RejectDraftPersonMessage: vi.fn(),
}))

vi.mock('../services/api.js', () => ({
  api: {
    getPendingPeopleApprovals: vi.fn(),
    approvePendingPerson: vi.fn(),
    rejectPendingPerson: vi.fn(),
    listOrgPending: vi.fn(),
    answerOrgQuestion: vi.fn(),
    approveOrgAction: vi.fn(),
    denyOrgAction: vi.fn(),
    gateApproveOrgAction: vi.fn(),
    gateRejectOrgAction: vi.fn(),
  },
  notify: vi.fn(),
}))

const stableVisibleRef = { current: true }
vi.mock('../lib/usePageVisible.js', () => ({
  usePageVisibleRef: () => stableVisibleRef,
  useVisibleCatchUp: () => {},
}))

beforeEach(() => vi.clearAllMocks())
afterEach(() => cleanup())

describe('HumanInLoop UX and reliability improvements', () => {
  it('resets activeFilter to all and decrements pending count immediately when the filtered category empties', async () => {
    WailsApp.GetHILItems.mockResolvedValue([{
      id: 'h1', node_name: 'Review post', workflow_name: 'Publisher', execution_id: 'exec-1',
      status: 'pending', readonly_data: {}, editable_data: {}, node_config: {},
      created_at: '2026-10-01 10:00:00',
    }])
    WailsApp.GetDraftPersonMessages.mockResolvedValue([])
    api.getPendingPeopleApprovals.mockResolvedValue([{
      id: 'lead-1', platform: 'LINKEDIN', platform_username: 'ada', full_name: 'Ada Lovelace',
      introduction: 'Hello Ada', created_at: '2026-10-01 10:00:00',
    }])
    api.listOrgPending.mockResolvedValue({ items: [] })
    api.rejectPendingPerson.mockResolvedValue({})

    const onCountChange = vi.fn()
    render(<HumanInLoop embedded isOpen onClose={() => {}} onPendingCountChange={onCountChange} />)

    await waitFor(() => expect(screen.getByText('Ada Lovelace')).toBeInTheDocument())
    expect(screen.getByText('Review post')).toBeInTheDocument()
    expect(onCountChange).toHaveBeenLastCalledWith(2)

    // Filter to Leads only -> workflow item hidden
    fireEvent.click(screen.getByRole('button', { name: /Leads \(1\)/ }))
    expect(screen.queryByText('Review post')).toBeNull()

    // Reject the only lead -> filter resets to All so workflow item reappears immediately
    fireEvent.click(screen.getByRole('button', { name: 'Reject' }))
    await waitFor(() => expect(screen.getByText('Review post')).toBeInTheDocument())
    expect(onCountChange).toHaveBeenLastCalledWith(1)
  })

  it('closes the embedded panel on Escape and allows dismissing error banners', async () => {
    WailsApp.GetHILItems.mockResolvedValue([])
    WailsApp.GetDraftPersonMessages.mockResolvedValue([])
    api.getPendingPeopleApprovals.mockResolvedValue([])
    api.listOrgPending.mockResolvedValue({ items: [], error: 'org daemon unreachable' })

    const onClose = vi.fn()
    render(<HumanInLoop embedded isOpen onClose={onClose} />)

    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent('org daemon unreachable')

    fireEvent.click(screen.getByRole('button', { name: 'Dismiss error' }))
    expect(screen.queryByRole('alert')).toBeNull()

    fireEvent.keyDown(window, { key: 'Escape' })
    expect(onClose).toHaveBeenCalledTimes(1)
  })

  it('prevents double-submitting an org question on rapid Enter presses while loading', async () => {
    let resolveAnswer
    WailsApp.GetHILItems.mockResolvedValue([])
    WailsApp.GetDraftPersonMessages.mockResolvedValue([])
    api.getPendingPeopleApprovals.mockResolvedValue([])
    api.listOrgPending.mockResolvedValue({
      items: [{ ref: 'q1', org: 'acme', kind: 'question', role: 'lead', text: 'Ship today?' }],
    })
    api.answerOrgQuestion.mockImplementation(() => new Promise((res) => { resolveAnswer = res }))

    render(<HumanInLoop />)

    const input = await screen.findByPlaceholderText('Type your answer…')
    fireEvent.change(input, { target: { value: 'Yes' } })
    fireEvent.keyDown(input, { key: 'Enter' })
    fireEvent.keyDown(input, { key: 'Enter' })

    expect(api.answerOrgQuestion).toHaveBeenCalledTimes(1)
    resolveAnswer({})
    await waitFor(() => expect(screen.queryByText('Ship today?')).toBeNull())
  })
})
