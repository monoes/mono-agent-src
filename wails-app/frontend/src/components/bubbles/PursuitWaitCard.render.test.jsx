// @vitest-environment jsdom
// #1833: a pursuit that waits for the person is a card in the inbox (the mission, why it waits, what to do); a goal check whose
// rubric criteria wait for their answers shows the check, and each yes or no goes through the answer binding (which asks the
// person in a native dialog) with the check's own id and dossier hash, one call per criterion.
import { describe, it, expect, vi, afterEach } from 'vitest'
import '@testing-library/jest-dom/vitest'
import { render, screen, fireEvent, cleanup, waitFor } from '@testing-library/react'
import '../../i18n.js'
import { PersonItemsProvider } from './PersonItemsContext.jsx'
import { PersonItemsInbox } from './PersonItemViews.jsx'
import { PursuitWaitCard } from './PursuitWaitCard.jsx'

afterEach(cleanup)

const wait = (extra = {}) => ({ id: 9, kind: 'pursuit_waiting', sessionId: 7, conversationId: 'c7', title: 'Ship the docs', waiting: 'wakes',
  waitingWhy: 'waiting for you: the pursuit woke the lead as often as it may since you last acted', next: 'Look at the mission and act on it.', ...extra })
const check = (over = {}) => ({ profile: {}, view: 'operator', check: { id: 41, session_id: 7, dossier: 'abcdef0123456789', reviewer_verdict: 'ok', reviewer_reason: '',
  results: [{ criterion: 'c0', kind: 'command', result: 'pass', exit_code: 0 }],
  rubric: [{ criterion: 'c1', spec: 'the docs read well', answer: '' }, { criterion: 'c2', spec: 'the changelog is clear', answer: 'yes' }], ...over } })

describe('pursuit_waiting in the inbox', () => {
  it('is a card with the mission title, why it waits and the next step', () => {
    render(<PersonItemsProvider value={{ items: [wait()], loaded: true, refresh: vi.fn(), answer: vi.fn(), openAgent: vi.fn() }}><PersonItemsInbox /></PersonItemsProvider>)
    const card = screen.getByTestId('pursuit-wait-card')
    expect(card).toHaveTextContent('Ship the docs')
    expect(screen.getByTestId('pursuit-wait-why')).toHaveTextContent('woke the lead as often')
    expect(screen.getByTestId('pursuit-wait-next')).toHaveTextContent('act on it')
    expect(screen.queryByTestId('goal-check')).toBeNull()
  })
  it('a goal check that waits shows its rubric, results, verdict and the unconfined notice', async () => {
    const api = { goalCheck: vi.fn().mockResolvedValue({ ...check(), notice: 'THIS CHECK RAN PROJECT COMMANDS WITHOUT CONFINEMENT' }), goalAnswer: vi.fn() }
    render(<PursuitWaitCard item={wait({ waiting: 'goal-answer', checkId: 41 })} api={api} />)
    expect(await screen.findByTestId('goal-check')).toHaveTextContent('the docs read well')
    expect(api.goalCheck).toHaveBeenCalledWith(7)
    expect(screen.getByTestId('goal-check-results')).toHaveTextContent('c0')
    expect(screen.getByTestId('goal-check-verdict')).toHaveTextContent('ok')
    expect(screen.getByTestId('goal-check-notice')).toHaveTextContent('WITHOUT CONFINEMENT')
    expect(screen.queryByTestId('goal-yes-c2')).toBeNull() // already answered
  })
  it('each answer is one call with the check id and dossier, and the check is read again', async () => {
    const api = { goalCheck: vi.fn().mockResolvedValue(check()), goalAnswer: vi.fn().mockResolvedValue({ ok: true }) }
    const done = vi.fn()
    render(<PursuitWaitCard item={wait({ waiting: 'goal-answer', checkId: 41 })} api={api} onAnswered={done} />)
    fireEvent.change(await screen.findByRole('textbox'), { target: { value: 'reads fine' } })
    fireEvent.click(screen.getByTestId('goal-yes-c1'))
    await waitFor(() => expect(api.goalAnswer).toHaveBeenCalledWith(7, 41, 'c1', true, 'reads fine', 'abcdef0123456789'))
    await waitFor(() => expect(api.goalCheck).toHaveBeenCalledTimes(2))
    expect(done).toHaveBeenCalled()
  })
  it('a declined or refused answer is shown, and nothing is read again', async () => {
    const api = { goalCheck: vi.fn().mockResolvedValue(check()), goalAnswer: vi.fn().mockResolvedValue({ error: 'declined; nothing changed', code: 'declined' }) }
    render(<PursuitWaitCard item={wait({ waiting: 'goal-answer', checkId: 41 })} api={api} />)
    fireEvent.click(await screen.findByTestId('goal-no-c1'))
    expect(await screen.findByRole('alert')).toHaveTextContent('declined')
    expect(api.goalAnswer).toHaveBeenCalledWith(7, 41, 'c1', false, '', 'abcdef0123456789')
    expect(api.goalCheck).toHaveBeenCalledTimes(1)
  })
  it('words the next step from the CLI id, never the terminal line, and keeps the line for an older CLI', () => {
    render(<PursuitWaitCard item={wait({ nextAction: 'act_on_mission', next: 'Read the goal check (task session goal check)' })} />)
    expect(screen.getByTestId('pursuit-wait-next')).not.toHaveTextContent('task session')
    expect(screen.getByTestId('pursuit-wait-next')).toHaveTextContent('look at the mission and act on it')
    cleanup()
    render(<PursuitWaitCard item={wait({ nextAction: 'not-an-id' })} />)
    expect(screen.getByTestId('pursuit-wait-next')).toHaveTextContent('act on it')
  })
  it('opens the agent by the lead chat when the item names no chat of its own', () => {
    const open = vi.fn()
    render(<PursuitWaitCard item={wait({ conversationId: undefined, leadConversationId: 'lead-1' })} onOpenAgent={open} />)
    fireEvent.click(screen.getByRole('button', { name: /open this agent/i }))
    expect(open).toHaveBeenCalledWith(expect.objectContaining({ conversationId: 'lead-1' }))
  })
  it('caps the note at 500 UTF-8 bytes, as the CLI does, without splitting a character', async () => {
    const api = { goalCheck: vi.fn().mockResolvedValue(check()), goalAnswer: vi.fn() }
    render(<PursuitWaitCard item={wait({ waiting: 'goal-answer', checkId: 41 })} api={api} />)
    const box = await screen.findByRole('textbox')
    const bytes = v => new TextEncoder().encode(v).length
    fireEvent.change(box, { target: { value: 'é'.repeat(300) } })
    expect(box.value).toBe('é'.repeat(250))
    fireEvent.change(box, { target: { value: 'a' + '😀'.repeat(200) } })
    expect(bytes(box.value)).toBeLessThanOrEqual(500)
    expect(box.value).toBe('a' + '😀'.repeat(124))
  })
  it('a newer check than the item named offers no answer buttons', async () => {
    const api = { goalCheck: vi.fn().mockResolvedValue(check({ id: 42 })), goalAnswer: vi.fn() }
    render(<PursuitWaitCard item={wait({ waiting: 'goal-answer', checkId: 41 })} api={api} />)
    await screen.findByTestId('goal-check')
    expect(screen.queryByTestId('goal-yes-c1')).toBeNull()
  })
})
