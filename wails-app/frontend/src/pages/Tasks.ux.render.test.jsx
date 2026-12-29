// @vitest-environment jsdom
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import '@testing-library/jest-dom/vitest'
import { render, screen, fireEvent, cleanup } from '@testing-library/react'
import i18n from '../i18n.js'

const tasksApi = vi.hoisted(() => ({
  board: vi.fn(),
  agentShell: vi.fn(() => Promise.resolve('')),
  show: vi.fn(() => Promise.resolve({ events: [] })),
  move: vi.fn(),
  approve: vi.fn(),
  archive: vi.fn(),
  add: vi.fn(),
  edit: vi.fn(),
  comment: vi.fn(),
}))

vi.mock('../services/tasks.js', () => ({
  tasksApi,
  onTasksChanged: () => () => {},
}))

import { TaskBoard } from './Tasks.jsx'

beforeEach(async () => {
  await i18n.changeLanguage('en')
  vi.clearAllMocks()
  tasksApi.agentShell.mockResolvedValue('')
})
afterEach(cleanup)

describe('Tasks UX & reliability', () => {
  it('surfaces a rejected board read with a Retry button and recovers', async () => {
    tasksApi.board.mockRejectedValueOnce(new Error('cli crashed'))
    render(<TaskBoard />)
    expect(await screen.findByRole('alert')).toHaveTextContent('cli crashed')

    tasksApi.board.mockResolvedValueOnce({
      rev: 1,
      profile: { id: 'p1', name: 'Work' },
      tasks: { inbox: [{ id: 1, title: 'Ship it', notes: '', position: 1, claim: null }] },
      counts: { inbox: 1 },
    })
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
    expect(await screen.findByText('Ship it')).toBeInTheDocument()
  })

  it('provides a clear button for the task search input', async () => {
    tasksApi.board.mockResolvedValue({
      rev: 1,
      profile: { id: 'p1', name: 'Work' },
      tasks: { inbox: [{ id: 1, title: 'Write docs', notes: '', position: 1, claim: null }] },
      counts: { inbox: 1 },
    })
    render(<TaskBoard />)
    await screen.findByText('Write docs')

    const input = screen.getByRole('searchbox')
    fireEvent.change(input, { target: { value: 'nomatch' } })
    expect(screen.queryByText('Write docs')).toBeNull()

    fireEvent.click(screen.getByRole('button', { name: 'Clear search' }))
    expect(input).toHaveValue('')
    expect(screen.getByText('Write docs')).toBeInTheDocument()
  })
})
