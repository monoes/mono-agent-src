// @vitest-environment jsdom
// A send queued for approval is not shown as sent: the compose box keeps the text and says why, and the
// history row carries its status instead of the "Sent" arrow.
import React from 'react'
import { describe, it, expect, vi, afterEach } from 'vitest'
import '@testing-library/jest-dom/vitest'
import { render, screen, cleanup, fireEvent, waitFor } from '@testing-library/react'
import '../i18n.js'

const compose = vi.fn()
const rows = vi.fn()
vi.mock('../components/ConfirmDialog.jsx', () => ({ confirm: () => Promise.resolve(true), default: () => null }))
vi.mock('../components/MessageDetailModal.jsx', () => ({ default: () => null }))
vi.mock('../components/StatusHistoryModal.jsx', () => ({ default: () => null }))
vi.mock('../components/ProfileDetails.jsx', () => ({
  ExperienceSection: () => null, EducationSection: () => null, ProfileDetailsSection: () => null,
}))
vi.mock('../services/api.js', () => {
  const base = {
    getPersonDetail: () => Promise.resolve({ id: 'p1', username: 'sam', platform: 'email', full_name: 'Sam' }),
    getPersonInteractions: () => Promise.resolve([]),
    getPersonPosts: () => Promise.resolve([]),
    getPersonMessages: () => Promise.resolve(rows()),
    getLatestPersonStatus: () => Promise.resolve(null),
    markPersonMessagesRead: () => Promise.resolve(null),
    listConnections: () => Promise.resolve([{ id: 'c1', account_id: 'me@example.test', label: 'me' }]),
    composePersonMessage: (...a) => compose(...a),
  }
  return {
    api: new Proxy(base, { get: (t, k) => (k in t ? t[k] : () => Promise.resolve([])) }),
    PLATFORM_COLORS: {}, STATE_COLORS: {},
  }
})
import Profile from './Profile.jsx'

afterEach(() => { cleanup(); compose.mockReset(); rows.mockReset() })

const row = (id, status) => ({ id, person_id: 'p1', direction: 'outbound', status, source: 'outlook', subject: id, body: 'b' })
const open = async () => {
  render(<Profile id="p1" onBack={() => {}} onOpenURL={() => {}} onOpenPost={() => {}} />)
  fireEvent.click(await screen.findByRole('button', { name: /^Messages/ }))
}

describe('Profile queued send', () => {
  it('shows a pending badge, not the Sent arrow, on a row that waits', async () => {
    rows.mockReturnValue([row('waiting', 'pending_approval'), row('gone', 'sent')])
    await open()
    expect(await screen.findByText('Pending approval')).toBeInTheDocument()
    expect(screen.getAllByTestId('comms-status')).toHaveLength(1)
    // Only the sent row carries the arrow titled Sent.
    expect(document.querySelectorAll('svg.lucide-arrow-up-right')).toHaveLength(1)
  })

  it('keeps the compose box and its text when the send was queued', async () => {
    rows.mockReturnValue([])
    compose.mockImplementation(() => {
      rows.mockReturnValue([row('waiting', 'pending_approval')])
      return Promise.reject(new Error('not sent: the message waits for approval in Human in Loop (item hil-7)'))
    })
    await open()
    fireEvent.click(await screen.findByRole('button', { name: 'Compose' }))
    const box = await screen.findByPlaceholderText('Write a message…')
    fireEvent.change(box, { target: { value: 'Hello Sam' } })
    await waitFor(() => expect(screen.getByRole('button', { name: 'Send' })).toBeEnabled())
    fireEvent.click(screen.getByRole('button', { name: 'Send' }))
    expect(await screen.findByText(/waits for approval in Human in Loop \(item hil-7\)/)).toBeInTheDocument()
    expect(screen.getByPlaceholderText('Write a message…')).toHaveValue('Hello Sam')
    expect(await screen.findByText('Pending approval')).toBeInTheDocument()
  })
})
