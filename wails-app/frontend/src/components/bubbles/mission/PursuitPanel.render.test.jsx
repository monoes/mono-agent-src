// @vitest-environment jsdom
// The pursuit panel in the mission strip: the first-run notice (the CLI's words), a visible Pause, what is missing (the CLI's
// readiness items) and the two authority switches, each written only through its binding after the operator's confirmation.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import '@testing-library/jest-dom/vitest'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import '../../../i18n.js'

const { sess, go, ask } = vi.hoisted(() => ({
  sess: { show: vi.fn(), pulse: vi.fn(), list: vi.fn(), board: vi.fn() },
  go: { PursuitHostStatus: vi.fn(), PursuitReadiness: vi.fn(), PursuitPause: vi.fn(), PursuitResume: vi.fn(), MissionChildrenState: vi.fn(), SetMissionChildren: vi.fn(), GetChatMissionToggle: vi.fn(), SetAgentApproval: vi.fn(), PursuitStart: vi.fn(), PursuitStartPreview: vi.fn(),
    PursuitSetJudge: vi.fn(), CoderHostRestart: vi.fn(), SetLeadSpendLimit: vi.fn(), AgentRoster: vi.fn() },
  ask: vi.fn(),
}))
vi.mock('../../../services/api.js', () => ({ api: { openURL: vi.fn() }, notify: vi.fn() }))
vi.mock('../../../services/taskSessions.js', () => ({ sessionsApi: sess }))
vi.mock('../../../wailsjs/go/main/App', () => go)
vi.mock('../../ConfirmDialog.jsx', () => ({ confirm: (...a) => ask(...a) }))
import MissionStrip from './MissionStrip.jsx'
import PursuitPanel, { Boundary } from './PursuitPanel.jsx'
import { forgetConversationSessions } from './useMissionSession.js'

const NOTICE = 'This mission will pursue its goal while you are away, but only after you accept it. Pause with `task session pursuit pause <session-id>`.'
const doc = state => ({ id: 7, title: 'Mission 7', goal: 'g', state, archived: false, rev: 1, budget_usd: 5, spent_usd: 1, counts: { done: 1, total: 2 }, conversation_id: 'c1' })
const j = o => Promise.resolve(JSON.stringify(o))
const strip = async (state = 'running') => {
  sess.list.mockResolvedValue({ sessions: [doc(state)] })
  sess.show.mockResolvedValue({ session: doc(state) })
  render(<MissionStrip conversationId="c1" />)
  await screen.findByTestId('mission-strip')
}
beforeEach(() => {
  vi.clearAllMocks(); forgetConversationSessions(); localStorage.clear()
  sess.pulse.mockResolvedValue({}); sess.board.mockResolvedValue({ tasks: {} })
  ask.mockResolvedValue(true)
  go.PursuitHostStatus.mockReturnValue(j({ notice: NOTICE, pauseCommand: 'task session pursuit pause', missing: 'judge-pin', reason: 'judge-pin missing: run `coder host pursuit judge set RUNTIME/MODEL`', pendingRestart: false }))
  go.PursuitReadiness.mockReturnValue(j({ ready: false, items: [{ id: 'judge_pin', status: 'missing', detail: 'no judge', fix: 'coder host pursuit judge set RUNTIME/MODEL' }, { id: 'goal', status: 'ok', detail: 'fine' }], pursuit: { started: false } }))
  go.MissionChildrenState.mockReturnValue(j({ missionChildrenEnabled: false }))
  go.GetChatMissionToggle.mockReturnValue(j({ settings: { agent_approval: 'off' } }))
  go.PursuitPause.mockReturnValue(j({ ok: true }))
  go.SetMissionChildren.mockReturnValue(j({ missionChildrenEnabled: true }))
  go.SetAgentApproval.mockReturnValue(j({ ok: true }))
  go.PursuitResume.mockReturnValue(j({ ok: true }))
  go.PursuitSetJudge.mockReturnValue(j({ ok: true }))
  go.CoderHostRestart.mockReturnValue(j({ stopped: true, started: true, running: true }))
  go.SetLeadSpendLimit.mockReturnValue(j({ ok: true }))
  go.AgentRoster.mockReturnValue(j({ runtimes: [{ runtime: 'codex', version: '1', installed: true, models: [{ model: 'gpt-5', state: 'ready' }] }] }))
})
afterEach(cleanup)

describe('pursuit panel', () => {
  it('shows the CLI notice and the idle reason on first run, and stays dismissed after Got it', async () => {
    await strip()
    expect(await screen.findByTestId('pursuit-notice')).toHaveTextContent(NOTICE)
    expect(screen.getByTestId('pursuit-status-idle')).toHaveTextContent('judge-pin missing')
    fireEvent.click(screen.getByTestId('pursuit-notice-dismiss'))
    expect(screen.queryByTestId('pursuit-notice')).toBeNull()
    expect(screen.getByTestId('pursuit-status-idle')).toBeInTheDocument() // only the explanation is dismissible
    cleanup(); forgetConversationSessions()
    await strip()
    await waitFor(() => expect(go.PursuitHostStatus).toHaveBeenCalledTimes(2))
    expect(screen.queryByTestId('pursuit-notice')).toBeNull()
    expect(await screen.findByTestId('pursuit-status-idle')).toBeInTheDocument()
  })
  it('a dismissal is per mission, not global, and never hides a pending restart', async () => {
    localStorage.setItem('monoagent-pursuit-notice-seen:99', '1') // another mission's dismissal
    go.PursuitHostStatus.mockReturnValue(j({ notice: NOTICE, pendingRestart: true }))
    await strip()
    expect(await screen.findByTestId('pursuit-notice')).toBeInTheDocument()
    fireEvent.click(screen.getByTestId('pursuit-notice-dismiss'))
    expect(screen.getByTestId('pursuit-status-restart')).toBeInTheDocument()
  })
  it('says plainly when the saved switch is off, with the fix, even after the notice was dismissed', async () => {
    localStorage.setItem('monoagent-pursuit-notice-seen:7', '1')
    go.PursuitHostStatus.mockReturnValue(j({ notice: NOTICE, savedOperatorOff: true }))
    await strip()
    expect(await screen.findByTestId('pursuit-status-off-saved')).toHaveTextContent('coder host pursuit on')
  })
  it('says an environment OFF must be unset, since the CLI cannot override it', async () => {
    go.PursuitHostStatus.mockReturnValue(j({ savedOperatorOff: false, operatorOff: true, host: { found: true, alive: true, pursuit: { offSource: 'env' } } }))
    await strip()
    const l = await screen.findByTestId('pursuit-status-off-env')
    expect(l).toHaveTextContent('MONOAGENT_PURSUIT_LOOP')
    expect(l).toHaveTextContent('unset')
  })
  it('an unreadable saved setting is "could not read", never "off"', async () => {
    go.PursuitHostStatus.mockReturnValue(j({ savedOperatorOff: null, readError: 'database is locked' }))
    await strip()
    expect(await screen.findByTestId('pursuit-status-read-error')).toHaveTextContent('Could not read')
    expect(screen.queryByTestId('pursuit-status-off-saved')).toBeNull()
  })
  it('says a restart is pending when the CLI does', async () => {
    go.PursuitHostStatus.mockReturnValue(j({ notice: NOTICE, pendingRestart: true }))
    await strip()
    expect(await screen.findByTestId('pursuit-status-restart')).toBeInTheDocument()
  })
  it('has a visible Pause button for a running mission; pressing it runs the pause binding for that session', async () => {
    go.PursuitReadiness.mockReturnValue(j({ items: [], pursuit: { started: true } }))
    await strip()
    const pause = await screen.findByTestId('pursuit-pause')
    await waitFor(() => expect(pause).toBeEnabled())
    fireEvent.click(pause)
    await waitFor(() => expect(go.PursuitPause).toHaveBeenCalledWith(7))
  })
  it('shows the CLI refusal of a pause and disables Pause while the CLI says no pursuit has started', async () => {
    await strip()
    await waitFor(() => expect(screen.getByTestId('pursuit-pause')).toBeDisabled())
    go.PursuitReadiness.mockReturnValue(j({ items: [], pursuit: { started: true } }))
    go.PursuitPause.mockReturnValue(j({ error: 'only the user can pause' }))
    cleanup(); forgetConversationSessions()
    await strip()
    await waitFor(() => expect(screen.getByTestId('pursuit-pause')).toBeEnabled())
    fireEvent.click(screen.getByTestId('pursuit-pause'))
    expect(await screen.findByTestId('pursuit-note')).toHaveTextContent('only the user can pause')
  })
  it('lists only what is missing, with the CLI fix', async () => {
    await strip()
    const li = await screen.findByTestId('pursuit-missing-judge_pin')
    expect(li).toHaveTextContent('coder host pursuit judge set RUNTIME/MODEL')
    expect(screen.queryByTestId('pursuit-missing-goal')).toBeNull()
  })
  // #1766: the CLI says which listed line already covers another.
  it('shows one line for a missing judge, not the host item the CLI says it covers', async () => {
    const fix = 'coder host pursuit judge set RUNTIME/MODEL'
    go.PursuitReadiness.mockReturnValue(j({ ready: false, items: [
      { id: 'host_loop', status: 'missing', detail: 'idle: judge-pin missing', fix, covered_by: 'judge_pin' },
      { id: 'judge_pin', status: 'missing', detail: 'no judge model is chosen yet (judge-pin missing)', fix },
      // covered by a line that is not listed: it stays, or nothing would say it
      { id: 'lead_cap', status: 'missing', detail: 'no spend cap', fix: 'x', covered_by: 'chat' },
    ], pursuit: { started: false } }))
    await strip()
    await screen.findByTestId('pursuit-missing-judge_pin')
    expect(screen.queryByTestId('pursuit-missing-host_loop')).toBeNull()
    expect(screen.getByTestId('pursuit-missing-lead_cap')).toBeInTheDocument()
    expect(screen.getByTestId('pursuit-missing').querySelectorAll('li')).toHaveLength(2)
  })
  it('turns the child-sessions switch on only after the operator confirms, and not when declined', async () => {
    await strip()
    const box = await screen.findByTestId('pursuit-children')
    await waitFor(() => expect(box).toBeEnabled())
    ask.mockResolvedValueOnce(false)
    fireEvent.click(box)
    await waitFor(() => expect(ask).toHaveBeenCalledTimes(1))
    expect(go.SetMissionChildren).not.toHaveBeenCalled()
    fireEvent.click(box)
    await waitFor(() => expect(go.SetMissionChildren).toHaveBeenCalledWith(true))
  })
  it('lead approval needs a ceiling above 0, then a confirmation, then writes agent_approval through the binding', async () => {
    await strip()
    const box = await screen.findByTestId('pursuit-approval')
    await waitFor(() => expect(box).toBeEnabled())
    fireEvent.click(box)
    expect(await screen.findByTestId('pursuit-note')).toBeInTheDocument()
    expect(ask).not.toHaveBeenCalled()
    expect(go.SetAgentApproval).not.toHaveBeenCalled()
    fireEvent.change(screen.getByTestId('pursuit-ceiling'), { target: { value: '4' } })
    fireEvent.click(box)
    await waitFor(() => expect(go.SetAgentApproval).toHaveBeenCalledWith('c1', true, 4))
  })
  it.each([
    ['items as an object', { items: { a: 1 }, pursuit: { started: true } }],
    ['items as a string', { items: 'nope', pursuit: 'x' }],
    ['items with junk entries', { items: [null, 5, 'x', { status: 'missing' }, { id: 'ok', status: 'missing', detail: { a: 1 }, fix: 7 }] }],
    ['a null document', null],
  ])('survives a malformed readiness: %s', async (_n, doc) => {
    go.PursuitReadiness.mockReturnValue(j(doc))
    await strip()
    expect(await screen.findByTestId('pursuit-pause')).toBeInTheDocument()
    expect(screen.getByTestId('mission-strip')).toBeInTheDocument()
  })
  it.each([
    ['notice as an object', { notice: { x: 1 }, missing: ['a'], pendingRestart: 'yes', host: 5 }],
    ['an array', [1, 2]],
    ['fields of the wrong type', { notice: 5, reason: {}, missing: 7, savedOperatorOff: 'true', operatorOff: true, host: { pursuit: [] } }],
  ])('survives a malformed status: %s', async (_n, doc) => {
    go.PursuitHostStatus.mockReturnValue(j(doc))
    go.MissionChildrenState.mockReturnValue(j({ missionChildrenEnabled: 'yes' }))
    go.GetChatMissionToggle.mockReturnValue(j({ settings: 3 }))
    await strip()
    expect(await screen.findByTestId('pursuit-pause')).toBeInTheDocument()
    expect(screen.queryByTestId('pursuit-notice')).toBeNull()
    expect(screen.getByTestId('pursuit-children')).toBeDisabled()
  })
  it('the error boundary contains a crash and shows the fallback', () => {
    const spy = vi.spyOn(console, 'error').mockImplementation(() => {})
    const Bomb = () => { throw new Error('boom') }
    render(<div data-testid="outside"><Boundary fallback="fallback text"><Bomb /></Boundary></div>)
    expect(screen.getByTestId('pursuit-panel-broken')).toHaveTextContent('fallback text')
    expect(screen.getByTestId('outside')).toBeInTheDocument()
    spy.mockRestore()
  })
  it('ignores the answer of an older request after the chat changed', async () => {
    let release
    go.PursuitHostStatus.mockImplementationOnce(() => new Promise(r => { release = r }))
    const { rerender } = render(<PursuitPanel sessionId={7} conversationId="c1" />)
    go.PursuitHostStatus.mockReturnValue(j({ notice: 'SECOND', missing: '' }))
    rerender(<PursuitPanel sessionId={7} conversationId="c2" />)
    expect(await screen.findByTestId('pursuit-notice')).toHaveTextContent('SECOND')
    release(JSON.stringify({ notice: 'STALE', missing: '' }))
    await new Promise(r => setTimeout(r, 20))
    expect(screen.queryByText('STALE')).toBeNull()
    expect(screen.getByTestId('pursuit-notice')).toHaveTextContent('SECOND')
  })
  it('a dismissal made on one mission does not hide the notice of the next one', async () => {
    const { rerender } = render(<PursuitPanel sessionId={7} conversationId="c1" />)
    fireEvent.click(await screen.findByTestId('pursuit-notice-dismiss'))
    expect(screen.queryByTestId('pursuit-notice')).toBeNull()
    rerender(<PursuitPanel sessionId={8} conversationId="c1" />)
    expect(await screen.findByTestId('pursuit-notice')).toBeInTheDocument()
  })
  it('Pause is disabled while in flight, and says Paused when it went through', async () => {
    go.PursuitReadiness.mockReturnValue(j({ items: [], pursuit: { started: true } }))
    let release
    go.PursuitPause.mockImplementation(() => new Promise(r => { release = r }))
    await strip()
    const pause = await screen.findByTestId('pursuit-pause')
    await waitFor(() => expect(pause).toBeEnabled())
    fireEvent.click(pause)
    await waitFor(() => expect(pause).toBeDisabled())
    fireEvent.click(pause)
    expect(go.PursuitPause).toHaveBeenCalledTimes(1)
    release(JSON.stringify({ ok: true }))
    expect(await screen.findByTestId('pursuit-done')).toHaveTextContent('Paused')
  })
  it('does not render for a finished mission', async () => {
    sess.list.mockResolvedValue({ sessions: [doc('done')] })
    sess.show.mockResolvedValue({ session: doc('done') })
    render(<MissionStrip conversationId="c1" />)
    await new Promise(r => setTimeout(r, 20))
    expect(screen.queryByTestId('pursuit-panel')).toBeNull()
  })
  it('stays calm when the CLI is not available: no notice, Pause still there', async () => {
    for (const k of ['PursuitHostStatus', 'PursuitReadiness', 'MissionChildrenState', 'GetChatMissionToggle']) go[k].mockReturnValue(j({ error: 'unavailable' }))
    await strip()
    expect(await screen.findByTestId('pursuit-pause')).toBeInTheDocument()
    expect(screen.queryByTestId('pursuit-notice')).toBeNull()
  })
})

// A started pursuit, as `task session pursuit readiness --json` shows it.
const started = (over = {}) => ({ ready: true, items: [{ id: 'goal', status: 'ok', detail: 'fine' }], pursuit: { started: true, state: 'running', needs: 'none', next: 'Nothing needed: the pursuit is working. Close the mission yourself when the goal is met.', next_action: 'none',
  progress: { seen: true, wakes_used: 2, wakes_max: 6, parked: 1, parked_max: 3, spent_away_usd: 1.5, budget_usd: 20, pct_max: 20, last_round: 'applied' }, ...over } })

describe('pursuit state, resume and fixes (#1831, #1832, #1836)', () => {
  it('shows the pursuit state, its counters and the next step in the app\'s words, never the CLI\'s command line', async () => {
    go.PursuitReadiness.mockReturnValue(j(started({ state: 'waiting', needs: 'you', waiting: 'wakes', why: 'waiting for you: the pursuit woke the lead as often as it may since you last acted',
      next: 'Look at the mission (task session pursuit resume)', next_action: 'act_on_mission' })))
    await strip()
    const box = await screen.findByTestId('pursuit-state')
    expect(screen.getByTestId('pursuit-state-state')).toHaveTextContent('waits')
    expect(screen.getByTestId('pursuit-state-state')).toHaveTextContent('needs you')
    expect(screen.getByTestId('pursuit-state-why')).toHaveTextContent('woke the lead as often')
    expect(screen.getByTestId('pursuit-state-counters')).toHaveTextContent('2 of 6 wake-ups')
    expect(screen.getByTestId('pursuit-state-counters')).toHaveTextContent('1 of 3 parked')
    expect(screen.getByTestId('pursuit-state-counters')).toHaveTextContent('$1.50 spent')
    expect(screen.getByTestId('pursuit-state-last-round')).toHaveTextContent('applied')
    expect(screen.getByTestId('pursuit-state-next')).toHaveTextContent('act on it')
    expect(box).not.toHaveTextContent('task session')
  })
  it('a paused pursuit offers Resume, not Pause; Resume runs the resume binding and reads again', async () => {
    go.PursuitReadiness.mockReturnValue(j(started({ state: 'paused', needs: 'you', next_action: 'resume_pursuit' })))
    await strip()
    const resume = await screen.findByTestId('pursuit-resume')
    expect(screen.queryByTestId('pursuit-pause')).toBeNull()
    const reads = go.PursuitReadiness.mock.calls.length
    fireEvent.click(resume)
    await waitFor(() => expect(go.PursuitResume).toHaveBeenCalledWith(7))
    expect(await screen.findByTestId('pursuit-done')).toHaveTextContent('Resumed')
    await waitFor(() => expect(go.PursuitReadiness.mock.calls.length).toBeGreaterThan(reads))
  })
  it('reads again on the session pulse and after a start, so Pause is enabled right after Start', async () => {
    go.PursuitReadiness.mockReturnValue(j({ ready: true, items: [], pursuit: { started: false } }))
    const { rerender } = render(<PursuitPanel sessionId={7} conversationId="c1" pulse={1} startedAt={0} />)
    await waitFor(() => expect(screen.getByTestId('pursuit-pause')).toBeDisabled())
    go.PursuitReadiness.mockReturnValue(j(started()))
    rerender(<PursuitPanel sessionId={7} conversationId="c1" pulse={1} startedAt={123} />)
    await waitFor(() => expect(screen.getByTestId('pursuit-pause')).toBeEnabled())
    const reads = go.PursuitReadiness.mock.calls.length
    const others = [go.PursuitHostStatus, go.MissionChildrenState, go.GetChatMissionToggle].map(f => f.mock.calls.length)
    rerender(<PursuitPanel sessionId={7} conversationId="c1" pulse={2} startedAt={123} />)
    await waitFor(() => expect(go.PursuitReadiness.mock.calls.length).toBe(reads + 1))
    // #1863: a pulse reads only the readiness (one CLI process), not the host status, the children switch or the chat settings
    expect([go.PursuitHostStatus, go.MissionChildrenState, go.GetChatMissionToggle].map(f => f.mock.calls.length)).toEqual(others)
  })
  it('a pulse during the first read does not lose the host status, the switches or the chat settings', async () => {
    let status
    go.PursuitHostStatus.mockReturnValueOnce(new Promise(r => { status = r }))
    const { rerender } = render(<PursuitPanel sessionId={7} conversationId="c1" pulse={1} startedAt={0} />)
    await waitFor(() => expect(go.PursuitHostStatus).toHaveBeenCalledTimes(1))
    rerender(<PursuitPanel sessionId={7} conversationId="c1" pulse={2} startedAt={0} />)
    await waitFor(() => expect(go.PursuitReadiness).toHaveBeenCalledTimes(2))
    status(JSON.stringify({ notice: NOTICE, pendingRestart: true }))
    expect(await screen.findByTestId('pursuit-status-restart')).toBeInTheDocument()
    expect(screen.getByTestId('pursuit-children')).toBeEnabled()
    expect(screen.getByTestId('pursuit-approval')).toBeEnabled()
  })
  it('a missing item the app can fix gets its control instead of the terminal command', async () => {
    go.PursuitReadiness.mockReturnValue(j({ ready: false, items: [
      { id: 'host_loop', status: 'missing', detail: 'the coder host is not running', fix: 'ask the operator to run `monoagentcli coder host run`', action: 'restart_host' },
      { id: 'judge_pin', status: 'missing', detail: 'no judge model is chosen yet', fix: 'ask the operator to run `monoagentcli coder host pursuit judge set`', action: 'choose_judge' },
      { id: 'lead_cap', status: 'missing', detail: 'the lead has no spend cap', fix: 'ask the operator to run `monoagentcli coder sessions settings set c1 --budget-usd N`', action: 'set_lead_cap' },
      { id: 'checker', status: 'missing', detail: 'no checker', fix: 'set MONOAGENT_PURSUIT_VERIFIER' },
    ], pursuit: { started: false } }))
    await strip()
    const list = await screen.findByTestId('pursuit-missing')
    expect(list).not.toHaveTextContent('ask the operator')
    expect(screen.getByTestId('pursuit-missing-checker')).toHaveTextContent('MONOAGENT_PURSUIT_VERIFIER') // no app fix: the CLI's words stay
    fireEvent.click(screen.getByTestId('pursuit-fix-restart'))
    await waitFor(() => expect(go.CoderHostRestart).toHaveBeenCalledTimes(1))
    const judge = screen.getByTestId('pursuit-fix-judge')
    await waitFor(() => expect(go.AgentRoster).toHaveBeenCalled())
    expect(screen.getByTestId('pursuit-fix-judge-set')).toBeDisabled()
    fireEvent.change(judge, { target: { value: 'codex/gpt-5' } })
    await waitFor(() => expect(screen.getByTestId('pursuit-fix-judge-set')).toBeEnabled())
    fireEvent.click(screen.getByTestId('pursuit-fix-judge-set'))
    await waitFor(() => expect(go.PursuitSetJudge).toHaveBeenCalledWith('codex/gpt-5'))
    expect(screen.getByTestId('pursuit-fix-cap-set')).toBeDisabled()
    fireEvent.change(screen.getByTestId('pursuit-fix-cap'), { target: { value: '15' } })
    await waitFor(() => expect(screen.getByTestId('pursuit-fix-cap-set')).toBeEnabled())
    fireEvent.click(screen.getByTestId('pursuit-fix-cap-set'))
    await waitFor(() => expect(go.SetLeadSpendLimit).toHaveBeenCalledWith('c1', 15))
  })
})
