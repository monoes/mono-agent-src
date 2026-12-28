// @vitest-environment jsdom
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import '@testing-library/jest-dom/vitest'
import { render, screen, fireEvent, waitFor, cleanup } from '@testing-library/react'
import i18n from '../i18n.js'

const apiMock = vi.hoisted(() => ({
  listPublications: vi.fn(),
  getPublicationStats: vi.fn(),
  getPublication: vi.fn(),
  openURL: vi.fn(),
}))

vi.mock('../services/api.js', () => ({ api: apiMock }))

import Publication from './Publication.jsx'

beforeEach(async () => {
  await i18n.changeLanguage('en')
  vi.clearAllMocks()
})
afterEach(cleanup)

describe('Publication UX & reliability', () => {
  it('shows Retry on list load failure and recovers', async () => {
    apiMock.listPublications.mockRejectedValueOnce(new Error('db busy'))
    apiMock.getPublicationStats.mockResolvedValue({ total: 0, by_platform: {}, by_kind: {} })

    render(<Publication profileId="p1" />)
    expect(await screen.findByRole('alert')).toHaveTextContent('db busy')

    apiMock.listPublications.mockResolvedValueOnce([{ id: 'pub-1', platform: 'x', kind: 'post', title: 'Launch', body: 'Live now' }])
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
    expect(await screen.findByText('Launch')).toBeInTheDocument()
  })

  it('clears active filters and closes detail modal on backdrop click or Escape', async () => {
    apiMock.listPublications.mockResolvedValue([{ id: 'pub-1', platform: 'x', kind: 'post', title: 'Launch', body: 'Live now' }])
    apiMock.getPublicationStats.mockResolvedValue({ total: 1, by_platform: { x: 1 }, by_kind: { post: 1 } })
    apiMock.getPublication.mockResolvedValue({ id: 'pub-1', platform: 'x', kind: 'post', title: 'Launch', body: 'Live now' })

    render(<Publication profileId="p1" />)
    await screen.findByText('Launch')

    const searchInput = screen.getByLabelText('Search')
    fireEvent.change(searchInput, { target: { value: 'hello' } })
    fireEvent.click(screen.getByRole('button', { name: 'Clear' }))
    expect(searchInput).toHaveValue('')

    fireEvent.click(screen.getByText('Launch'))
    const dialog = await screen.findByRole('dialog')
    fireEvent.click(dialog) // backdrop click
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())

    fireEvent.click(screen.getByText('Launch'))
    await screen.findByRole('dialog')
    fireEvent.keyDown(window, { key: 'Escape' })
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  })
})
