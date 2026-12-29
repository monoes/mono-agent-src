// @vitest-environment jsdom
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import '@testing-library/jest-dom/vitest'
import { render, screen, fireEvent, waitFor, cleanup } from '@testing-library/react'
import i18n from '../i18n.js'

const apiMock = vi.hoisted(() => ({
  getAllPersonMessages: vi.fn(),
  markPersonMessagesRead: vi.fn(() => Promise.resolve()),
}))

vi.mock('../services/api.js', () => ({ api: apiMock }))
vi.mock('../lib/commsStatus.js', async () => {
  const actual = await vi.importActual('../lib/commsStatus.js')
  return { ...actual, onCommsChanged: () => () => {} }
})

import Communications from './Communications.jsx'

function deferred() {
  let resolve, reject
  const promise = new Promise((res, rej) => { resolve = res; reject = rej })
  return { promise, resolve, reject }
}

beforeEach(async () => {
  await i18n.changeLanguage('en')
  vi.clearAllMocks()
})
afterEach(cleanup)

describe('Communications UX & reliability', () => {
  it('drops stale responses when switching filters quickly', async () => {
    const first = deferred()
    const second = deferred()
    apiMock.getAllPersonMessages
      .mockResolvedValueOnce([
        { id: 'm1', source: 'email', person_full_name: 'Alice', subject: 'Initial', status: 'pending_approval', read_at: '2026-01-01T00:00:00Z' },
      ])
      .mockReturnValueOnce(first.promise)
      .mockReturnValueOnce(second.promise)

    render(<Communications />)
    expect(await screen.findByText('Initial')).toBeInTheDocument()

    // Rapidly switch status filters: pending_approval -> sent
    fireEvent.click(screen.getByTestId('status-filter-pending_approval'))
    fireEvent.click(screen.getByTestId('status-filter-sent'))

    second.resolve([
      { id: 'm3', source: 'email', person_full_name: 'Carol', subject: 'Newest Sent', status: 'sent', read_at: '2026-01-01T00:00:00Z' },
    ])
    expect(await screen.findByText('Newest Sent')).toBeInTheDocument()

    // Older pending_approval response arrives late and must be ignored.
    first.resolve([
      { id: 'm2', source: 'email', person_full_name: 'Bob', subject: 'Stale Pending', status: 'pending_approval', read_at: '2026-01-01T00:00:00Z' },
    ])
    await waitFor(() => expect(screen.getByText('Newest Sent')).toBeInTheDocument())
    expect(screen.queryByText('Stale Pending')).toBeNull()
  })

  it('shows role=alert with Retry button on load error and labels modal close button', async () => {
    apiMock.getAllPersonMessages.mockRejectedValueOnce(new Error('bridge unavailable'))
    render(<Communications />)
    expect(await screen.findByRole('alert')).toHaveTextContent('bridge unavailable')

    apiMock.getAllPersonMessages.mockResolvedValueOnce([
      { id: 'm1', source: 'email', person_full_name: 'Alice', subject: 'Hello', body: 'World', read_at: '2026-01-01T00:00:00Z' },
    ])
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
    const row = await screen.findByText('Hello')
    fireEvent.click(row)
    expect(screen.getByRole('button', { name: 'Close' })).toBeInTheDocument()
  })
})
