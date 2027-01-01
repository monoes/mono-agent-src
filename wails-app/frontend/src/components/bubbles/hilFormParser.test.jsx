// @vitest-environment jsdom
import React from 'react'
import { describe, it, expect, vi, afterEach } from 'vitest'
import '@testing-library/jest-dom/vitest'
import { render, screen, fireEvent, waitFor, cleanup } from '@testing-library/react'
import { parseHilMessage, formatHilAnswers, isLikelyTruncatedHilMessage } from './hilFormParser.js'
import { PersonItemsInbox } from './PersonItemViews.jsx'
import { PersonItemsProvider } from './PersonItemsContext.jsx'
import { api } from '../../services/api.js'

const confirmMock = vi.hoisted(() => vi.fn())
vi.mock('../ConfirmDialog.jsx', () => ({
  confirm: (...a) => confirmMock(...a),
}))

vi.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (k, vars) => (vars?.count != null ? `${k}:${vars.count}` : k) }),
}))

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

describe('hilFormParser', () => {
  it('parses a structured hil-form JSON block and strips it from prose markdown', () => {
    const raw = `**19 of 20 applications are submitted.**

\`\`\`hil-form
{
  "summary": "Pick one option below to finish #20.",
  "questions": [
    {"id": "munich", "label": "Work from Munich office?", "type": "choice", "options": ["Yes", "Remote only"]},
    {"id": "salary", "label": "Target salary?", "type": "text", "placeholder": "e.g. 120k EUR"}
  ]
}
\`\`\``
    const res = parseHilMessage(raw)
    expect(res.structured).toBe(true)
    expect(res.summary).toBe('Pick one option below to finish #20.')
    expect(res.markdown).toBe('**19 of 20 applications are submitted.**')
    expect(res.questions).toHaveLength(2)
    expect(res.questions[0].type).toBe('choice')
    expect(res.questions[1].type).toBe('text')
  })

  it('extracts interactive fallback questions from plain Markdown tables and bullets', () => {
    const raw = `| Question | Applications affected |
|---|---|
| Is it OK for a company to keep your details in a talent pool? | alpas, Hades Resources |
| What salary range and start date may we give? | Many more roles |`
    const res = parseHilMessage(raw)
    expect(res.structured).toBe(false)
    expect(res.questions).toHaveLength(2)
    expect(res.questions[0].type).toBe('boolean')
    expect(res.questions[0].hint).toBe('alpas, Hades Resources')
    expect(res.questions[1].type).toBe('text')
  })

  it('formats selected answers and optional note cleanly', () => {
    const qs = [
      { id: 'q1', label: 'Work from Munich?' },
      { id: 'q2', label: 'Salary?' },
    ]
    const out = formatHilAnswers(qs, { q1: 'Yes', q2: '130k EUR' }, 'Go ahead!')
    expect(out).toContain('- Work from Munich?: Yes')
    expect(out).toContain('- Salary?: 130k EUR')
    expect(out).toContain('Go ahead!')
  })
})

describe('PausedAgentCard interactive HIL UI', () => {
  it('renders Markdown table and submits interactive hil-form answers via api.steerBoss', async () => {
    const steerSpy = vi.spyOn(api, 'steerBoss').mockResolvedValue({})
    const item = {
      id: 4888,
      kind: 'boss_paused',
      refId: 13,
      conversationId: 'boss-conv',
      frontDeskConversationId: 'front-conv',
      lastMessage: `**19 of 20 submitted**

| Role | Status |
|---|---|
| Flexa | Needs office answer |

\`\`\`hil-form
{
  "summary": "Answer below so I can finish #20.",
  "questions": [
    {"id": "office", "label": "Work from Munich office?", "type": "choice", "options": ["Yes, Munich is fine", "Remote only"]},
    {"id": "auth", "label": "Work authorization?", "type": "text", "placeholder": "EU / Blue Card"}
  ]
}
\`\`\``,
    }

    render(
      <PersonItemsProvider value={{ items: [item], loaded: true, refresh: vi.fn(), answer: vi.fn(), review: vi.fn(), expand: vi.fn(), openAgent: vi.fn() }}>
        <PersonItemsInbox onNavigate={vi.fn()} />
      </PersonItemsProvider>
    )

    // Markdown table is rendered as real <table>, raw JSON fence is stripped
    expect(screen.getByRole('table')).toBeInTheDocument()
    expect(screen.getByText('Answer below so I can finish #20.')).toBeInTheDocument()
    expect(screen.queryByText(/hil-form/)).not.toBeInTheDocument()

    // Select a choice pill and type a text answer
    fireEvent.click(screen.getByRole('button', { name: 'Yes, Munich is fine' }))
    fireEvent.change(screen.getByPlaceholderText('EU / Blue Card'), { target: { value: 'EU citizen' } })

    fireEvent.click(screen.getByRole('button', { name: /personItem.submitAnswersAndResume/i }))

    await waitFor(() => {
      expect(steerSpy).toHaveBeenCalledWith(
        'front-conv',
        expect.stringContaining('- Work from Munich office?: Yes, Munich is fine')
      )
      expect(steerSpy).toHaveBeenCalledWith(
        'front-conv',
        expect.stringContaining('- Work authorization?: EU citizen')
      )
    })
  })

  // gui-frontend-5: strips unclosed hil-form fences and salvages complete
  // questions, and PausedAgentCard fetches the full turn when truncated.
  it('salvages truncated hil-form blocks without showing raw JSON and recovers full message from chat history', async () => {
    const truncated = `${'Status update line.\n'.repeat(100)}\n\`\`\`hil-form\n{"summary":"Need answers","questions":[{"id":"q1","label":"Relocate?","type":"boolean"},{"id":"q2","label":"Cut off…`
    expect(isLikelyTruncatedHilMessage(truncated)).toBe(true)
    const partial = parseHilMessage(truncated)
    expect(partial.markdown).not.toContain('hil-form')
    expect(partial.markdown).not.toContain('"questions"')
    expect(partial.questions).toHaveLength(1)
    expect(partial.questions[0].label).toBe('Relocate?')

    const fullMsg = `${'Status update line.\n'.repeat(100)}\n\`\`\`hil-form\n{"summary":"Full summary","questions":[{"id":"q1","label":"Relocate?","type":"boolean"},{"id":"q2","label":"Start date?","type":"text"}]}\n\`\`\``
    vi.spyOn(api, 'getChatTurns').mockResolvedValue({ items: [{ id: 'turn-1' }] })
    vi.spyOn(api, 'getChatEvents').mockResolvedValue({
      items: [{ seq: 1, type: 'assistant.delta', payload: { text: fullMsg } }],
      hasMore: false,
    })

    const item = {
      id: 4901,
      kind: 'boss_paused',
      refId: 14,
      conversationId: 'boss-conv-long',
      frontDeskConversationId: 'front-conv-long',
      lastMessage: truncated,
    }
    render(
      <PersonItemsProvider value={{ items: [item], loaded: true, refresh: vi.fn(), answer: vi.fn(), review: vi.fn(), expand: vi.fn(), openAgent: vi.fn() }}>
        <PersonItemsInbox onNavigate={vi.fn()} />
      </PersonItemsProvider>
    )

    await waitFor(() => {
      expect(screen.getByText('Full summary')).toBeInTheDocument()
      expect(screen.getByText('Start date?')).toBeInTheDocument()
    })
  })

  // gui-frontend-6: Approve all / Reject all hidden unless item carries real
  // pendingApprovals; when shown, requires confirmation and sends typed answers.
  it('hides bulk approve/reject when no pending approvals exist, and confirms + keeps typed answers when they do', async () => {
    const steerSpy = vi.spyOn(api, 'steerBoss').mockResolvedValue({})
    const noApprovalsItem = {
      id: 4902,
      kind: 'boss_paused',
      refId: 15,
      conversationId: 'boss-1',
      frontDeskConversationId: 'front-1',
      lastMessage: 'What salary range should I use?',
    }
    const { unmount } = render(
      <PersonItemsProvider value={{ items: [noApprovalsItem], loaded: true, refresh: vi.fn(), answer: vi.fn(), review: vi.fn(), expand: vi.fn(), openAgent: vi.fn() }}>
        <PersonItemsInbox onNavigate={vi.fn()} />
      </PersonItemsProvider>
    )
    expect(screen.queryByRole('button', { name: /personItem\.approveAll/i })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /personItem\.rejectAll/i })).not.toBeInTheDocument()
    unmount()

    // Fallback card with empty lastMessage hides bulk approve/reject even if pendingApprovals is populated.
    const emptyMessageItem = {
      ...noApprovalsItem,
      id: 49025,
      lastMessage: '   ',
      pendingApprovals: [{ id: 'a0', title: 'Stale approval' }],
    }
    const { unmount: unmountEmpty } = render(
      <PersonItemsProvider value={{ items: [emptyMessageItem], loaded: true, refresh: vi.fn(), answer: vi.fn(), review: vi.fn(), expand: vi.fn(), openAgent: vi.fn() }}>
        <PersonItemsInbox onNavigate={vi.fn()} />
      </PersonItemsProvider>
    )
    expect(screen.queryByRole('button', { name: /personItem\.approveAll/i })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /personItem\.rejectAll/i })).not.toBeInTheDocument()
    unmountEmpty()

    const withApprovalsItem = {
      ...noApprovalsItem,
      id: 4903,
      pendingApprovals: [{ id: 'a1', title: 'Submit to Acme Corp' }],
    }
    render(
      <PersonItemsProvider value={{ items: [withApprovalsItem], loaded: true, refresh: vi.fn(), answer: vi.fn(), review: vi.fn(), expand: vi.fn(), openAgent: vi.fn() }}>
        <PersonItemsInbox onNavigate={vi.fn()} />
      </PersonItemsProvider>
    )

    const textarea = screen.getByPlaceholderText('personItem.replyPlaceholder')
    fireEvent.change(textarea, { target: { value: 'Target 130k EUR' } })

    // Cancel confirm → nothing sent, draft preserved.
    confirmMock.mockResolvedValueOnce(false)
    fireEvent.click(screen.getByRole('button', { name: /personItem\.approveAll/i }))
    await waitFor(() => expect(confirmMock).toHaveBeenCalledTimes(1))
    expect(steerSpy).not.toHaveBeenCalled()
    expect(textarea).toHaveValue('Target 130k EUR')

    // Confirm → sends approval together with the typed answer.
    confirmMock.mockResolvedValueOnce(true)
    fireEvent.click(screen.getByRole('button', { name: /personItem\.approveAll/i }))
    await waitFor(() => {
      expect(steerSpy).toHaveBeenCalledWith(
        'front-1',
        expect.stringContaining('Target 130k EUR')
      )
    })
  })

  // gui-frontend-7: paused-agent card never renders live <img> for remote Markdown images.
  it('blocks remote Markdown images in PausedAgentCard', () => {
    const item = {
      id: 4904,
      kind: 'boss_paused',
      refId: 16,
      conversationId: 'boss-img',
      frontDeskConversationId: 'front-img',
      lastMessage: 'See ![exfil](https://evil.example/p?d=secret) for details.',
    }
    const { container } = render(
      <PersonItemsProvider value={{ items: [item], loaded: true, refresh: vi.fn(), answer: vi.fn(), review: vi.fn(), expand: vi.fn(), openAgent: vi.fn() }}>
        <PersonItemsInbox onNavigate={vi.fn()} />
      </PersonItemsProvider>
    )
    expect(container.querySelector('img')).toBeNull()
    expect(screen.getByText(/exfil/)).toBeInTheDocument()
  })
})
