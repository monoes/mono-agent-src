// @vitest-environment jsdom
import React from 'react'
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import '@testing-library/jest-dom/vitest'
import '../i18n.js'
import { render, screen, fireEvent, waitFor, cleanup } from '@testing-library/react'
import Applications from './Applications.jsx'
import Documents from './Documents.jsx'
import People from './People.jsx'
import FileViewerModal from '../components/FileViewerModal.jsx'
import * as WailsApp from '../wailsjs/go/main/App'
import { api } from '../services/api.js'

vi.mock('../wailsjs/go/main/App', () => ({
  GetApplications: vi.fn(),
  GetApplication: vi.fn(),
  AddApplication: vi.fn(),
  SetApplicationStatus: vi.fn(),
  ListProfileDocuments: vi.fn(),
  ListExcludedDocuments: vi.fn(),
  SearchProfileKnowledge: vi.fn(),
  GetProfileDocumentText: vi.fn(),
  GetProfileDocumentData: vi.fn(),
  OpenPathWithOS: vi.fn(),
}))

vi.mock('../services/api.js', () => ({
  api: {
    getPeople: vi.fn(),
    getPeopleCount: vi.fn(),
    getPeopleTagsMap: vi.fn(),
    getAllPersonMessages: vi.fn(),
    deletePeople: vi.fn(),
    openURL: vi.fn(),
  },
  notify: vi.fn(),
  subscribeEvent: () => () => {},
  onMonomindInitEvent: () => () => {},
  onDocumentsChanged: () => () => {},
}))

vi.mock('../lib/useMonomindNotInitialized.js', () => ({
  useMonomindNotInitialized: () => [false],
}))

vi.mock('../lib/useReloadOnActivate', () => ({
  useReloadOnActivate: () => {},
}))

beforeEach(() => vi.clearAllMocks())
afterEach(() => cleanup())

describe('Applications loading, error retry, and search clear', () => {
  it('shows loading state before fetch resolves and allows retrying failed loads', async () => {
    let rejectFirst
    WailsApp.GetApplications.mockImplementationOnce(() => new Promise((_, rej) => { rejectFirst = rej }))
    WailsApp.GetApplications.mockResolvedValueOnce([
      { id: 'a1', title: 'Frontend Engineer', company: 'Acme', kind: 'job', status: 'pending', tags: [], updated_at: '2026-10-01' },
    ])

    render(<Applications />)
    expect(screen.getByText('Loading applications…')).toBeInTheDocument()

    rejectFirst(new Error('network blip'))
    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent('network blip')

    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
    await waitFor(() => expect(screen.getByText('Frontend Engineer')).toBeInTheDocument())
    expect(screen.queryByRole('alert')).toBeNull()

    const searchInput = screen.getByLabelText('Search title, company, tags...')
    fireEvent.change(searchInput, { target: { value: 'zzz' } })
    expect(screen.queryByText('Frontend Engineer')).toBeNull()

    fireEvent.click(screen.getByRole('button', { name: 'Clear search' }))
    expect(screen.getByText('Frontend Engineer')).toBeInTheDocument()
  })
})

describe('Documents loading and dismissible search results', () => {
  it('shows loading state and lets the user close semantic search results', async () => {
    let resolveDocs
    WailsApp.ListProfileDocuments.mockImplementationOnce(() => new Promise((res) => { resolveDocs = res }))
    WailsApp.ListExcludedDocuments.mockResolvedValue([])
    WailsApp.SearchProfileKnowledge.mockResolvedValue([
      { score: 0.91, path: 'notes.md', excerpt: 'Important finding' },
    ])

    render(<Documents />)
    expect(screen.getByText('Loading documents…')).toBeInTheDocument()

    resolveDocs([])
    await waitFor(() => expect(screen.queryByText('Loading documents…')).toBeNull())

    const input = screen.getByLabelText('Search your uploaded documents...')
    fireEvent.change(input, { target: { value: 'finding' } })
    fireEvent.submit(input.closest('form'))

    await waitFor(() => expect(screen.getByText('Important finding')).toBeInTheDocument())
    fireEvent.click(screen.getByRole('button', { name: 'Close search results' }))
    expect(screen.queryByText('Important finding')).toBeNull()
  })
})

describe('People stale tags fetch guard and clear search', () => {
  it('drops stale tags responses when filters change mid-flight', async () => {
    let resolveSlowTags
    api.getPeople
      .mockResolvedValueOnce([{ id: 'p1', username: 'alice', platform: 'X', full_name: 'Alice' }])
      .mockResolvedValueOnce([{ id: 'p2', username: 'bob', platform: 'LINKEDIN', full_name: 'Bob' }])
    api.getPeopleCount.mockResolvedValue(1)
    api.getAllPersonMessages.mockResolvedValue([])
    api.getPeopleTagsMap
      .mockImplementationOnce(() => new Promise((res) => { resolveSlowTags = res }))
      .mockResolvedValueOnce({ p2: [{ id: 't2', name: 'VIP', color: '#10b981' }] })

    render(<People />)
    await waitFor(() => expect(api.getPeopleTagsMap).toHaveBeenCalledTimes(1))

    // Trigger a newer load before the first tags map resolves
    fireEvent.click(screen.getByRole('button', { name: 'Refresh' }))
    await waitFor(() => expect(screen.getByText('@bob')).toBeInTheDocument())
    await waitFor(() => expect(screen.getByText('VIP')).toBeInTheDocument())

    // Now resolve the stale first tags call -> must NOT overwrite Bob's tags
    resolveSlowTags({ p1: [{ id: 't1', name: 'StaleTag', color: '#ef4444' }] })
    await new Promise((r) => setTimeout(r, 20))
    expect(screen.getByText('VIP')).toBeInTheDocument()
    expect(screen.queryByText('StaleTag')).toBeNull()
  })
})

describe('FileViewerModal stale fetch guard and accessible close button', () => {
  it('ignores a slow response from a previous document when switching docs', async () => {
    let resolveFirst
    WailsApp.GetProfileDocumentText
      .mockImplementationOnce(() => new Promise((res) => { resolveFirst = res }))
      .mockResolvedValueOnce('Second doc text')

    const { rerender } = render(
      <FileViewerModal doc={{ id: 'd1', filename: 'a.txt', size_bytes: 10 }} onClose={() => {}} />
    )
    expect(screen.getByRole('button', { name: 'Close' })).toBeInTheDocument()

    rerender(
      <FileViewerModal doc={{ id: 'd2', filename: 'b.txt', size_bytes: 20 }} onClose={() => {}} />
    )
    await waitFor(() => expect(screen.getByText('Second doc text')).toBeInTheDocument())

    resolveFirst('Stale first doc text')
    await new Promise((r) => setTimeout(r, 20))
    expect(screen.getByText('Second doc text')).toBeInTheDocument()
    expect(screen.queryByText('Stale first doc text')).toBeNull()
  })
})
