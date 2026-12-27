// @vitest-environment jsdom
import React from 'react'
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import '@testing-library/jest-dom/vitest'
import { render, screen, fireEvent, waitFor, cleanup } from '@testing-library/react'
import '../../i18n.js'

// The entry warning alert and the simplified start form of the open-ended chat mode. The CLI decides (availability,
// the charter, the phrase); the form shows a concise warning + OK first, then a clean form with smart defaults tucked
// inside collapsible Advanced options, and one Approve button (the native dialog is the barrier).
const getChat = vi.fn(), onChat = vi.fn()
const { openStartApi } = vi.hoisted(() => ({ openStartApi: { entry: vi.fn(), render: vi.fn(), start: vi.fn(), roster: vi.fn(), catalog: vi.fn(), suggestCriteria: vi.fn() } }))
vi.mock('../../lib/openStartApi.js', () => ({ openStartApi }))

import { OpenStartForm } from './OpenStartForm.jsx'

const HASH = 'ab12cd34' + 'e'.repeat(56)
const ENTRY = { mode_available: true, run_exists: false, platform: 'linux', not_defended: 'What this mode does NOT defend against:\n  - It adds no isolation.' }
const PREVIEW = { start_token: 'tok-1', hash: HASH, lines: ['spending', 'host_settings'], lift_count: 2, text: `CHARTER ${HASH}\nGoal: ship it`, phrase_template: 'I understand: lift <N> lines, charter <first 8 characters of the hash>' }
const PHRASE = 'I understand: lift 2 lines, charter ab12cd34' // the app's to derive; the page never shows or sends it

beforeEach(() => {
  vi.clearAllMocks()
  getChat.mockReset(); getChat.mockReturnValue({ id: 'chat-7' }); onChat.mockReset()
  openStartApi.entry.mockResolvedValue(ENTRY)
  openStartApi.roster.mockResolvedValue({ error: 'no roster' })
  openStartApi.catalog.mockResolvedValue([])
  openStartApi.render.mockResolvedValue(PREVIEW)
  openStartApi.start.mockResolvedValue({ ok: true, started: true, output: '{"run_id":"p/1"}', detail: '', code: '' })
  openStartApi.suggestCriteria.mockResolvedValue({ criteria: [{ kind: 'rubric', text: 'All acceptance criteria for shipping are verified.' }], source: 'ai' })
})
afterEach(cleanup)

const type = (label, value) => fireEvent.change(screen.getByLabelText(label), { target: { value } })

async function dismissAlert() {
  await screen.findByTestId('open-warning-alert')
  fireEvent.click(screen.getByRole('button', { name: 'OK' }))
  await screen.findByLabelText('Goal')
}

function openAdvanced() {
  const toggle = screen.getByTestId('open-advanced-toggle')
  if (toggle.getAttribute('aria-expanded') !== 'true') fireEvent.click(toggle)
}

async function fillForm({ budget = 'unlimited', withPins = true } = {}) {
  type('Goal', 'ship it')
  fireEvent.click(screen.getByRole('button', { name: '+ Add command check' }))
  type('Check 1: Command to run', 'go test ./...')
  type('Check 1: Expected output', 'ok')
  if (budget === 'fixed') {
    fireEvent.click(screen.getByLabelText('Fixed budget'))
    type('Budget in USD', '5')
  } else if (budget === 'unlimited') {
    fireEvent.click(screen.getByLabelText('Unlimited'))
  }
  if (withPins) {
    openAdvanced()
    type('Boss provider', 'anthropic'); type('Boss model', 'opus'); type('Boss version', '4')
    type('Verifier provider', 'anthropic'); type('Verifier model', 'sonnet'); type('Verifier version', '4')
    type('Judging policy', 'default')
  }
}

describe('the entry warning alert', () => {
  it('shows a concise warning about not stopping until done and AI credit overuse with an OK button, then reveals the form', async () => {
    render(<OpenStartForm getChat={getChat} onChat={onChat} />)
    const alert = await screen.findByTestId('open-warning-alert')
    expect(alert).toHaveAttribute('role', 'alertdialog')
    expect(alert).toHaveTextContent(/won't stop until/i)
    expect(alert).toHaveTextContent(/AI credits/i)
    expect(screen.queryByLabelText('Goal')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Review' })).toBeNull()
    expect(screen.queryByText(/There is no human approval during the run/)).toBeNull()

    fireEvent.click(screen.getByRole('button', { name: 'OK' }))
    expect(screen.queryByTestId('open-warning-alert')).toBeNull()
    expect(screen.getByLabelText('Goal')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Review' })).toBeInTheDocument()
    expect(screen.queryByTestId('open-howto')).toBeNull()
  })
  it('shows the unmissable "running without peer-credential binding" warning, and none for a bound machine', async () => {
    const W = 'running without peer-credential binding: this machine cannot run it (old kernel)'
    openStartApi.entry.mockResolvedValue({ ...ENTRY, warning: W })
    render(<OpenStartForm getChat={getChat} onChat={onChat} />)
    expect(await screen.findByTestId('open-unbound-warning')).toHaveTextContent(W)
    fireEvent.click(screen.getByRole('button', { name: 'OK' }))
    expect(screen.getByTestId('open-unbound-warning')).toHaveTextContent(W)
    expect(screen.getByRole('button', { name: 'Review' })).toBeInTheDocument()
    cleanup()
    openStartApi.entry.mockResolvedValue(ENTRY)
    render(<OpenStartForm getChat={getChat} onChat={onChat} />)
    await dismissAlert()
    expect(screen.queryByTestId('open-unbound-warning')).toBeNull()
  })
  it('names the reason immediately without an OK gate when the mode cannot start here', async () => {
    openStartApi.entry.mockResolvedValue({ ...ENTRY, mode_available: false, reason: 'containment unavailable: cgroup v2 delegation to the user: not writable' })
    render(<OpenStartForm getChat={getChat} onChat={onChat} />)
    expect(await screen.findByTestId('open-unavailable')).toHaveTextContent('cgroup v2 delegation to the user')
    expect(screen.queryByTestId('open-warning-alert')).toBeNull()
    expect(screen.queryByRole('button', { name: 'OK' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Review' })).toBeNull()
  })
  it('does not offer a form when the probe could not be read', async () => {
    openStartApi.entry.mockResolvedValue({ error: 'the CLI is not here' })
    render(<OpenStartForm getChat={getChat} onChat={onChat} />)
    expect(await screen.findByTestId('open-unavailable')).toHaveTextContent('the CLI is not here')
    expect(screen.queryByTestId('open-warning-alert')).toBeNull()
  })
})

describe('the simplified form and defaults', () => {
  it('defaults budget to Unlimited, shows USD input only for Fixed, and maps both to the charter', async () => {
    render(<OpenStartForm getChat={getChat} onChat={onChat} />)
    await dismissAlert()
    expect(screen.getByLabelText('Unlimited')).toBeChecked()
    expect(screen.getByLabelText('Fixed budget')).not.toBeChecked()
    expect(screen.queryByLabelText('Budget in USD')).toBeNull()
    await fillForm({ budget: 'fixed' })
    fireEvent.click(screen.getByRole('button', { name: 'Review' }))
    await waitFor(() => expect(openStartApi.render).toHaveBeenCalledTimes(1))
    expect(openStartApi.render.mock.calls[0][0].limits.budget_micro).toBe(5000000)
    expect(openStartApi.render.mock.calls[0][0].limits.no_ceiling).toBeUndefined()
  })
  it('suggests a check when none are filled, and validates any added check that is left blank', async () => {
    openStartApi.roster.mockResolvedValue(ROSTER)
    render(<OpenStartForm getChat={getChat} onChat={onChat} />)
    await dismissAlert()
    type('Goal', 'ship it')
    fireEvent.click(screen.getByRole('button', { name: 'Review' }))
    expect(await screen.findByTestId('open-suggest-criteria')).toBeInTheDocument()
    expect(openStartApi.render).not.toHaveBeenCalled()
    fireEvent.click(screen.getByTestId('open-suggest-accept'))
    await waitFor(() => expect(openStartApi.render).toHaveBeenCalledTimes(1))
    expect(openStartApi.render.mock.calls[0][0].criteria).toEqual([{ kind: 'rubric', text: 'All acceptance criteria for shipping are verified.' }])
    expect(openStartApi.render.mock.calls[0][0].limits.no_ceiling).toBe(true)
    expect(openStartApi.render.mock.calls[0][0].lines).toEqual(['spending', 'secrets_vault', 'outbound_third_party', 'install_software', 'host_settings'])

    fireEvent.click(screen.getByRole('button', { name: '+ Add goal check' }))
    fireEvent.click(screen.getByRole('button', { name: 'Review' }))
    expect(await screen.findByText(/complete each added check/i)).toBeInTheDocument()
    expect(openStartApi.render).toHaveBeenCalledTimes(1)
  })
})

describe('AI success criterion suggestion on Review', () => {
  it('calls suggestCriteria(goal, bossPin) with empty criteria and does not call render until Accept & continue', async () => {
    openStartApi.roster.mockResolvedValue(ROSTER)
    render(<OpenStartForm getChat={getChat} onChat={onChat} />)
    await dismissAlert()
    await waitFor(() => expect(openStartApi.roster).toHaveBeenCalled())
    type('Goal', 'build a dark mode toggle')
    fireEvent.click(screen.getByRole('button', { name: 'Review' }))

    const card = await screen.findByTestId('open-suggest-criteria')
    expect(card).toHaveAttribute('role', 'region')
    expect(openStartApi.suggestCriteria).toHaveBeenCalledWith('build a dark mode toggle', { provider: 'claude', model: 'opus', version: '2.1' })
    expect(openStartApi.render).not.toHaveBeenCalled()

    fireEvent.click(screen.getByTestId('open-suggest-accept'))
    await waitFor(() => expect(openStartApi.render).toHaveBeenCalledTimes(1))
    expect(openStartApi.render.mock.calls[0][0].criteria).toEqual([{ kind: 'rubric', text: 'All acceptance criteria for shipping are verified.' }])
    expect(await screen.findByTestId('open-review')).toBeInTheDocument()
    expect(screen.queryByTestId('open-suggest-criteria')).toBeNull()
  })

  it('lets the user edit the suggested criterion before accepting, and passes the edited text to render', async () => {
    openStartApi.roster.mockResolvedValue(ROSTER)
    render(<OpenStartForm getChat={getChat} onChat={onChat} />)
    await dismissAlert()
    type('Goal', 'build a dark mode toggle')
    fireEvent.click(screen.getByRole('button', { name: 'Review' }))

    await screen.findByTestId('open-suggest-criteria')
    const input = screen.getByLabelText('Suggested check 1')
    expect(input).toHaveValue('All acceptance criteria for shipping are verified.')
    fireEvent.change(input, { target: { value: 'Dark mode persists across reloads and passes unit tests.' } })

    fireEvent.click(screen.getByTestId('open-suggest-accept'))
    await waitFor(() => expect(openStartApi.render).toHaveBeenCalledTimes(1))
    expect(openStartApi.render.mock.calls[0][0].criteria).toEqual([{ kind: 'rubric', text: 'Dark mode persists across reloads and passes unit tests.' }])
    expect(await screen.findByTestId('open-review')).toBeInTheDocument()
  })

  it('dismisses the suggestion card without calling render when clicking Write my own', async () => {
    openStartApi.roster.mockResolvedValue(ROSTER)
    render(<OpenStartForm getChat={getChat} onChat={onChat} />)
    await dismissAlert()
    type('Goal', 'ship it')
    fireEvent.click(screen.getByRole('button', { name: 'Review' }))

    await screen.findByTestId('open-suggest-criteria')
    fireEvent.click(screen.getByTestId('open-suggest-dismiss'))
    expect(screen.queryByTestId('open-suggest-criteria')).toBeNull()
    expect(openStartApi.render).not.toHaveBeenCalled()
  })

  it('skips suggestCriteria and calls render directly when criteria are already filled', async () => {
    render(<OpenStartForm getChat={getChat} onChat={onChat} />)
    await dismissAlert()
    await fillForm()
    fireEvent.click(screen.getByRole('button', { name: 'Review' }))

    await waitFor(() => expect(openStartApi.render).toHaveBeenCalledTimes(1))
    expect(openStartApi.suggestCriteria).not.toHaveBeenCalled()
    expect(screen.queryByTestId('open-suggest-criteria')).toBeNull()
  })

  it('shows an error alert when suggestCriteria fails and clears pending suggestions when goal is edited', async () => {
    openStartApi.roster.mockResolvedValue(ROSTER)
    openStartApi.suggestCriteria.mockResolvedValueOnce({ error: 'model unavailable' })
    render(<OpenStartForm getChat={getChat} onChat={onChat} />)
    await dismissAlert()
    type('Goal', 'ship it')
    fireEvent.click(screen.getByRole('button', { name: 'Review' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('model unavailable')
    expect(openStartApi.render).not.toHaveBeenCalled()

    // Retry succeeds, then editing goal clears the card
    fireEvent.click(screen.getByRole('button', { name: 'Review' }))
    await screen.findByTestId('open-suggest-criteria')
    type('Goal', 'ship it v2')
    expect(screen.queryByTestId('open-suggest-criteria')).toBeNull()
  })
})

describe('advanced options', () => {
  it('is collapsed by default and holds authority lines (all except destructive_local and platform_caps checked), limits, pins, per-ask, and not_defended', async () => {
    render(<OpenStartForm getChat={getChat} onChat={onChat} />)
    await dismissAlert()
    const toggle = screen.getByTestId('open-advanced-toggle')
    expect(toggle).toHaveAttribute('aria-expanded', 'false')
    expect(screen.queryByTestId('open-advanced-panel')).toBeNull()
    expect(screen.queryByTestId('open-not-defended')).toBeNull()
    expect(screen.queryByLabelText('Spending')).toBeNull()

    fireEvent.click(toggle)
    expect(toggle).toHaveAttribute('aria-expanded', 'true')
    expect(screen.getByTestId('open-advanced-panel')).toBeInTheDocument()
    for (const name of ['Spending', 'Secrets and the vault', 'Outbound to third parties', 'Installing software', 'Host settings']) {
      expect(screen.getByLabelText(name)).toBeChecked()
    }
    expect(screen.getByLabelText('Destructive local actions')).not.toBeChecked()
    expect(screen.getByLabelText('Platform caps')).not.toBeChecked()
    expect(screen.getByTestId('open-line-platform_caps')).toHaveTextContent(/by name only/)
    expect(screen.getByTestId('open-not-defended')).toHaveTextContent('does NOT defend against')
    expect(screen.getByTestId('open-platform')).toHaveTextContent('linux')
  })
  it('auto-expands Advanced options when clicking Review fails on an advanced field (such as missing model pins)', async () => {
    render(<OpenStartForm getChat={getChat} onChat={onChat} />)
    await dismissAlert()
    expect(screen.getByTestId('open-advanced-toggle')).toHaveAttribute('aria-expanded', 'false')
    type('Goal', 'ship it')
    fireEvent.click(screen.getByRole('button', { name: 'Review' }))
    expect(await screen.findByTestId('open-advanced-panel')).toBeInTheDocument()
    expect(screen.getByTestId('open-advanced-toggle')).toHaveAttribute('aria-expanded', 'true')
    expect(screen.getByText(/Pin the boss/)).toBeInTheDocument()
    expect(openStartApi.render).not.toHaveBeenCalled()
  })
})

describe('the review and the one Approve button', () => {
  async function toReview(props = { getChat, onChat }, opts) {
    render(<OpenStartForm {...props} />)
    await dismissAlert()
    await fillForm(opts)
    fireEvent.click(screen.getByRole('button', { name: 'Review' }))
    return screen.findByTestId('open-review')
  }
  it('shows the full hash and every lifted line, has one Approve button and nothing to type, and never shows the phrase', async () => {
    const review = await toReview()
    expect(review).toHaveTextContent(HASH)
    expect(review).toHaveTextContent('spending')
    expect(review).toHaveTextContent('host_settings')
    expect(review).toHaveTextContent("operating system's own window")
    expect(document.body.textContent).not.toContain(PHRASE)
    expect(document.body.textContent).not.toContain('<first 8 characters of the hash>')
    expect(screen.queryByLabelText('Type the phrase')).toBeNull()
    expect(review.querySelector('input, textarea')).toBeNull()
    expect(screen.getAllByRole('button', { name: 'Approve' })).toHaveLength(1)
  })
  it('one press of Approve starts with the token and the chat the CLI makes the boss behind, sends no phrase, and shows the answer', async () => {
    await toReview()
    const start = screen.getByRole('button', { name: 'Approve' })
    expect(start).toBeEnabled()
    fireEvent.click(start)
    await waitFor(() => expect(openStartApi.start).toHaveBeenCalledTimes(1))
    const args = openStartApi.start.mock.calls[0]
    expect(args).toHaveLength(3) // charter, token, chat: no phrase
    const [charter, token, chat] = args
    expect([token, chat, charter.goal, charter.lines]).toEqual(['tok-1', { id: 'chat-7' }, 'ship it', ['spending', 'secrets_vault', 'outbound_third_party', 'install_software', 'host_settings']])
    expect(JSON.stringify(args)).not.toContain(PHRASE)
    expect(await screen.findByTestId('open-started')).toBeInTheDocument()
  })
  it('shows the CLI\'s refusal and does not look started', async () => {
    openStartApi.start.mockResolvedValue({ ok: false, started: false, output: '', detail: 'the phrase does not match; nothing started', code: 'invalid_input' })
    await toReview()
    fireEvent.click(screen.getByRole('button', { name: 'Approve' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('the phrase does not match; nothing started')
    expect(screen.queryByTestId('open-started')).toBeNull()
  })
  it('after a stale or used token Approve is disabled and the person is told to preview again', async () => {
    openStartApi.start.mockResolvedValue({ ok: false, started: false, state: 'not_started', detail: 'this preview was already used or has expired', code: 'token' })
    await toReview()
    fireEvent.click(screen.getByRole('button', { name: 'Approve' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('already used or has expired')
    expect(screen.getByRole('button', { name: 'Approve' })).toBeDisabled()
    expect(screen.getByTestId('open-stale')).toHaveTextContent('Review')
    expect(openStartApi.start).toHaveBeenCalledTimes(1)
  })
  it('while the native confirmation is open it says so, marks the button busy and links the intro', async () => {
    let finish
    openStartApi.start.mockReturnValue(new Promise(res => { finish = res }))
    await toReview()
    const btn = screen.getByRole('button', { name: 'Approve' })
    const intro = document.getElementById(btn.getAttribute('aria-describedby'))
    expect(intro).toHaveTextContent("operating system's own window")
    expect(btn).toHaveAttribute('aria-busy', 'false')
    fireEvent.click(btn)
    expect(await screen.findByTestId('open-waiting')).toHaveTextContent('Waiting for the confirmation window')
    expect(screen.getByRole('button', { name: 'Approve' })).toHaveAttribute('aria-busy', 'true')
    finish({ ok: false, started: false, state: 'not_started', detail: 'the confirmation was declined; nothing started', code: 'declined' })
    await screen.findByRole('alert')
    expect(screen.queryByTestId('open-waiting')).toBeNull()
  })
  it('cannot start without a way to get its chat, and says so', async () => {
    await toReview({ getChat: null })
    expect(screen.getByRole('button', { name: 'Approve' })).toBeDisabled()
    expect(screen.getByTestId('open-no-boss')).toBeInTheDocument()
    expect(openStartApi.start).not.toHaveBeenCalled()
  })
  it('shows the CLI\'s words when the preview is refused', async () => {
    openStartApi.render.mockResolvedValue({ error: 'the charter is invalid: the goal is empty', code: 'invalid_input' })
    render(<OpenStartForm getChat={getChat} onChat={onChat} />)
    await dismissAlert()
    await fillForm()
    fireEvent.click(screen.getByRole('button', { name: 'Review' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('the goal is empty')
    expect(screen.queryByTestId('open-review')).toBeNull()
  })
})

describe('after the start', () => {
  async function toStart(props = { getChat, onChat }) {
    render(<OpenStartForm {...props} />)
    await dismissAlert()
    await fillForm()
    fireEvent.click(screen.getByRole('button', { name: 'Review' }))
    await screen.findByTestId('open-review')
    fireEvent.click(screen.getByRole('button', { name: 'Approve' }))
  }
  it('cannot be submitted again, tells the nav to look, and calls onStarted with the CLI\'s words', async () => {
    const onStarted = vi.fn(); const seen = vi.fn()
    window.addEventListener('monoagent:controlroom-changed', seen)
    render(<OpenStartForm getChat={getChat} onChat={onChat} onStarted={onStarted} />)
    await dismissAlert()
    await fillForm()
    fireEvent.click(screen.getByRole('button', { name: 'Review' }))
    await screen.findByTestId('open-review')
    fireEvent.click(screen.getByRole('button', { name: 'Approve' }))
    expect(await screen.findByTestId('open-started')).toHaveTextContent('p/1')
    expect(screen.getByRole('button', { name: 'Approve' })).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Review' })).toBeDisabled()
    expect(openStartApi.start).toHaveBeenCalledTimes(1)
    expect(onStarted).toHaveBeenCalledTimes(1)
    expect(seen).toHaveBeenCalled()
    window.removeEventListener('monoagent:controlroom-changed', seen)
  })
  it('says the run may have started when the outcome is unknown, and offers no second start', async () => {
    openStartApi.start.mockResolvedValue({ ok: false, started: false, state: 'unknown', detail: 'the run may have started: check the Control room and press Stop', code: 'unknown' })
    await toStart()
    expect(await screen.findByTestId('open-unknown')).toHaveTextContent('may have started')
    expect(screen.getByRole('button', { name: 'Approve' })).toBeDisabled()
  })
  it('shows busy and the native dialog refusals in the CLI\'s words and allows a new preview', async () => {
    openStartApi.start.mockResolvedValue({ ok: false, started: false, state: 'not_started', detail: 'no native confirmation dialog is available here', code: 'no_native_dialog' })
    await toStart()
    expect(await screen.findByRole('alert')).toHaveTextContent('no native confirmation dialog')
    expect(screen.queryByTestId('open-started')).toBeNull()
  })
})

describe('accessibility', () => {
  it('gives each Remove button its own name, and links an error to its field', async () => {
    render(<OpenStartForm getChat={getChat} onChat={onChat} />)
    await dismissAlert()
    fireEvent.click(screen.getByRole('button', { name: '+ Add command check' }))
    fireEvent.click(screen.getByRole('button', { name: '+ Add goal check' }))
    expect(screen.getByRole('button', { name: 'Remove check 1' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Remove check 2' })).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Review' }))
    const err = await screen.findByText(/Say what the run is for/)
    expect(screen.getByLabelText('Goal')).toHaveAttribute('aria-describedby', err.id)
    expect(screen.getByLabelText('Goal')).toHaveAttribute('aria-invalid', 'true')
  })
  it('moves focus to the review when it appears', async () => {
    render(<OpenStartForm getChat={getChat} onChat={onChat} />)
    await dismissAlert()
    await fillForm()
    fireEvent.click(screen.getByRole('button', { name: 'Review' }))
    const review = await screen.findByTestId('open-review')
    await waitFor(() => expect(review).toHaveFocus())
  })
})

describe('the goal counter and a failed call', () => {
  it('shows how many of 2000 characters the goal has and refuses more', async () => {
    render(<OpenStartForm getChat={getChat} onChat={onChat} />)
    await dismissAlert()
    type('Goal', 'x'.repeat(2001))
    expect(screen.getByTestId('open-goal-count')).toHaveTextContent('2001/2000')
    fireEvent.click(screen.getByRole('button', { name: 'Review' }))
    expect(await screen.findByText(/at most 2000 characters/)).toBeInTheDocument()
    expect(openStartApi.render).not.toHaveBeenCalled()
  })
  it('shows the unknown state, not a plain error, when the start call itself throws', async () => {
    openStartApi.start.mockRejectedValue(new Error('bridge closed'))
    render(<OpenStartForm getChat={getChat} onChat={onChat} />)
    await dismissAlert()
    await fillForm()
    fireEvent.click(screen.getByRole('button', { name: 'Review' }))
    await screen.findByTestId('open-review')
    fireEvent.click(screen.getByRole('button', { name: 'Approve' }))
    expect(await screen.findByTestId('open-unknown')).toHaveTextContent('may have started')
    expect(screen.getByRole('button', { name: 'Approve' })).toBeDisabled()
  })
})

describe('the started view and a second review', () => {
  it('shows only the CLI\'s words for a started run, not its raw document', async () => {
    openStartApi.start.mockResolvedValue({ ok: true, started: true, state: 'started', output: '{"run_id":"p/1","charter_id":"c","hash":"deadbeef","generation":1,"anchor_bound":false}', detail: '', code: '' })
    render(<OpenStartForm getChat={getChat} onChat={onChat} />)
    await dismissAlert()
    await fillForm()
    fireEvent.click(screen.getByRole('button', { name: 'Review' }))
    await screen.findByTestId('open-review')
    fireEvent.click(screen.getByRole('button', { name: 'Approve' }))
    const started = await screen.findByTestId('open-started')
    expect(started).toHaveTextContent('p/1')
    expect(started.textContent).not.toMatch(/[{}"]|deadbeef/)
  })
  it('a second review starts clean: the old refusal is gone and the new review has focus', async () => {
    openStartApi.start.mockResolvedValue({ ok: false, started: false, state: 'not_started', detail: 'the confirmation was declined; nothing started', code: 'declined' })
    openStartApi.render.mockResolvedValueOnce({ ...PREVIEW, start_token: 'tok-1' }).mockResolvedValueOnce({ ...PREVIEW, start_token: 'tok-2' })
    render(<OpenStartForm getChat={getChat} onChat={onChat} />)
    await dismissAlert()
    await fillForm()
    fireEvent.click(screen.getByRole('button', { name: 'Review' }))
    await screen.findByTestId('open-review')
    fireEvent.click(screen.getByRole('button', { name: 'Approve' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('declined')
    fireEvent.click(screen.getByRole('button', { name: 'Review' }))
    await waitFor(() => expect(openStartApi.render).toHaveBeenCalledTimes(2))
    const review = await screen.findByTestId('open-review')
    await waitFor(() => expect(review).toHaveFocus())
    expect(screen.queryByText(/declined/)).toBeNull()
  })
})

describe('after an unknown outcome', () => {
  it('warns that a run may exist on the next review', async () => {
    openStartApi.start.mockResolvedValue({ ok: false, started: false, state: 'unknown', detail: 'the run may have started', code: 'unknown' })
    render(<OpenStartForm getChat={getChat} onChat={onChat} />)
    await dismissAlert()
    await fillForm()
    fireEvent.click(screen.getByRole('button', { name: 'Review' }))
    await screen.findByTestId('open-review')
    fireEvent.click(screen.getByRole('button', { name: 'Approve' }))
    await screen.findByTestId('open-unknown')
    expect(await screen.findByTestId('open-may-exist')).toHaveTextContent('may already exist')
  })
})

describe('the chat of the start and the boss\'s first turn', () => {
  async function toStart() {
    render(<OpenStartForm getChat={getChat} onChat={onChat} />)
    await dismissAlert()
    await fillForm()
    fireEvent.click(screen.getByRole('button', { name: 'Review' }))
    await screen.findByTestId('open-review')
    fireEvent.click(screen.getByRole('button', { name: 'Approve' }))
  }
  it('hands the chat the person is in to the preview and to the start, and a chat the start made to onChat', async () => {
    getChat.mockReturnValue({ spec: { runtime: 'claude', access: 'full' } })
    openStartApi.start.mockResolvedValue({ ok: false, started: false, state: 'not_started', detail: 'the entry is refused', code: 'invalid_input', chat: { id: 'made-1' } })
    await toStart()
    await screen.findByRole('alert')
    expect(openStartApi.render.mock.calls[0][1]).toEqual({ spec: { runtime: 'claude', access: 'full' } })
    expect(openStartApi.start.mock.calls[0][2]).toEqual({ spec: { runtime: 'claude', access: 'full' } })
    expect(onChat).toHaveBeenCalledWith({ id: 'made-1' })
  })
  it('says the boss has no first turn, never silently, and keeps the run shown as started', async () => {
    openStartApi.start.mockResolvedValue({ ok: true, started: true, output: '{"run_id":"p/1","first_turn":"failed","first_turn_error":"host not running"}', detail: '', code: '' })
    await toStart()
    expect(await screen.findByTestId('open-started')).toHaveTextContent('p/1')
    expect(screen.getByTestId('open-no-first-turn')).toHaveTextContent('the boss has no first turn')
  })
  it('shows no first-turn warning when the turn was queued', async () => {
    openStartApi.start.mockResolvedValue({ ok: true, started: true, output: '{"run_id":"p/1","first_turn":"queued"}', detail: '', code: '' })
    await toStart()
    await screen.findByTestId('open-started')
    expect(screen.queryByTestId('open-no-first-turn')).toBeNull()
    expect(screen.queryByTestId('open-boss-tools')).toBeNull()
  })
  // #1863: the start's warning that the boss's runtime has no monoagent MCP server (stderr under --json) is shown in words.
  it('says the boss may find none of its tools when the start warned so, never naming a terminal command', async () => {
    openStartApi.start.mockResolvedValue({ ok: true, started: true, output: '{"run_id":"p/1","first_turn":"queued"}', detail: '', code: '', boss_tools_missing: true })
    await toStart()
    await screen.findByTestId('open-started')
    expect(screen.getByTestId('open-boss-tools')).toHaveTextContent('none of its tools')
    expect(screen.getByTestId('open-boss-tools')).not.toHaveTextContent('monoagentcli')
  })
})

const ROSTER = { runtimes: [
  { runtime: 'claude', installed: true, version: '2.1', models: [{ model: 'sonnet', state: 'ready' }, { model: 'opus', state: 'ready' }] },
  { runtime: 'codex', installed: true, version: '0.9', models: [{ model: 'gpt', state: 'ready' }] },
] }

describe('the lists of the form', () => {
  it('fill the boss and a different verifier from the roster, as lists', async () => {
    openStartApi.roster.mockResolvedValue(ROSTER)
    render(<OpenStartForm getChat={getChat} onChat={onChat} />)
    await dismissAlert()
    openAdvanced()
    await waitFor(() => expect(screen.getByLabelText('Boss provider')).toHaveValue('claude'))
    expect(screen.getByLabelText('Boss provider').tagName).toBe('SELECT')
    expect(screen.getByLabelText('Boss model')).toHaveValue('opus')
    expect(screen.getByLabelText('Boss version')).toHaveValue('2.1')
    const verifier = ['Verifier provider', 'Verifier model'].map(l => screen.getByLabelText(l).value).join('/')
    expect(verifier).not.toBe('claude/opus')
    expect(screen.getByLabelText('Judging policy')).toHaveValue('default')
    expect(screen.getByLabelText('Judging policy').tagName).toBe('SELECT')
  })
  it('follow the provider: its models only, and a chosen model keeps the pin whole', async () => {
    openStartApi.roster.mockResolvedValue(ROSTER)
    render(<OpenStartForm getChat={getChat} onChat={onChat} />)
    await dismissAlert()
    openAdvanced()
    await waitFor(() => expect(screen.getByLabelText('Boss provider')).toHaveValue('claude'))
    expect([...screen.getByLabelText('Boss model').options].map(o => o.value)).toEqual(['sonnet', 'opus'])
    fireEvent.change(screen.getByLabelText('Boss provider'), { target: { value: 'codex' } })
    expect(screen.getByLabelText('Boss model')).toHaveValue('gpt')
    expect(screen.getByLabelText('Boss version')).toHaveValue('0.9')
  })
  it('never overwrite a pin the person chose before the roster came', async () => {
    let resolve
    openStartApi.roster.mockReturnValue(new Promise(r => { resolve = r }))
    render(<OpenStartForm getChat={getChat} onChat={onChat} />)
    await dismissAlert()
    openAdvanced()
    type('Boss provider', 'mine'); type('Boss model', 'm'); type('Boss version', '1')
    resolve(ROSTER)
    await new Promise(r => setTimeout(r, 20))
    expect(screen.getByLabelText('Boss provider')).toHaveValue('mine')
  })
  it('starts a charter with only the goal written when the roster fills the pins (after accepting suggested criterion)', async () => {
    openStartApi.roster.mockResolvedValue(ROSTER)
    render(<OpenStartForm getChat={getChat} onChat={onChat} />)
    await dismissAlert()
    type('Goal', 'ship it')
    fireEvent.click(screen.getByRole('button', { name: 'Review' }))
    await screen.findByTestId('open-suggest-criteria')
    fireEvent.click(screen.getByTestId('open-suggest-accept'))
    await waitFor(() => expect(openStartApi.render).toHaveBeenCalled())
    const charter = openStartApi.render.mock.calls[0][0]
    expect(charter.criteria).toEqual([{ kind: 'rubric', text: 'All acceptance criteria for shipping are verified.' }])
    expect(charter.limits.no_ceiling).toBe(true)
    expect(charter.pins.judging_policy).toBe('default')
    expect(charter.pins.boss.provider).toBe('claude')
    expect(charter.per_ask.ask_tasks).toBe(5)
  })
  it('make the per-ask limits lists', async () => {
    render(<OpenStartForm getChat={getChat} onChat={onChat} />)
    await dismissAlert()
    openAdvanced()
    expect(screen.getByLabelText('Let the boss approve small asks by itself')).toBeChecked() // on by default (#1814)
    for (const l of ['Per-ask spend (USD)', 'Per-ask tasks', 'Per-ask depth', 'Run cap spend (USD)', 'Run cap tasks']) expect(screen.getByLabelText(l).tagName).toBe('SELECT')
  })
  it('fill the lists from the installed runtimes\' own model lists when the roster holds no validated model', async () => {
    openStartApi.roster.mockResolvedValue({ runtimes: [{ runtime: 'claude', installed: true, version: '2', models: [] }] })
    openStartApi.catalog.mockResolvedValue([{ provider: 'claude', version: '2.1', models: ['opus', 'sonnet'] }, { provider: 'codex', version: 'unknown', models: ['gpt-x'] }])
    render(<OpenStartForm getChat={getChat} onChat={onChat} />)
    await dismissAlert()
    openAdvanced()
    await waitFor(() => expect(screen.getByLabelText('Boss provider').tagName).toBe('SELECT'))
    expect(screen.getByLabelText('Boss provider')).toHaveValue('claude')
    expect(screen.getByLabelText('Boss model')).toHaveValue('opus')
    expect(screen.getByLabelText('Boss version')).toHaveValue('2.1')
    expect(screen.getByLabelText('Verifier model')).toHaveValue('sonnet')
  })
  it('keep the typed pin fields when the roster is empty or unreadable', async () => {
    render(<OpenStartForm getChat={getChat} onChat={onChat} />)
    await dismissAlert()
    openAdvanced()
    expect(screen.getByLabelText('Boss provider').tagName).toBe('INPUT')
  })
})
