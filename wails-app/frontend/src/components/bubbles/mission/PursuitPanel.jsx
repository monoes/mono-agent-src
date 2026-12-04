import { Component, useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Pause, Play } from 'lucide-react'
import { confirm } from '../../ConfirmDialog.jsx'
import { pursuitSwitchApi as api } from '../../../lib/pursuitSwitchApi.js'
import { modelChoices } from '../../../lib/openCharter.js'
import './mission.css'

// What a Mission chat's pursuit is, what is missing for it, how to pause it, and the two switches that widen what a mission may do.
// The page renders the CLI's documents (`coder host pursuit status`, `task session pursuit readiness`) and shows the CLI's own words;
// it decides nothing. Only the explanatory notice can be dismissed (per mission: a page preference); the status line (restart
// pending, idle reason, off, unreadable) is always shown. Every document is shape-checked before use, and a bad one can never take
// the mission strip down (the boundary below). Every write is the operator's click; a CLI refusal is shown as it is.
// A started pursuit shows its state, why it waits, who has to act, its counters and the next step (worded here from the CLI's
// next_action id, never a terminal command), and Pause or Resume by its state. A missing item the app can fix carries the CLI's
// action id and gets its control (choose the judge, restart the coder host, set the lead's limit); each binding asks the person in
// a native dialog. The panel reads everything again after a start (startedAt) and after a write; the session's pulse (pulse) reads
// only the readiness, the one document a mission's change moves (each read is a CLI process).

const seenKey = id => `monoagent-pursuit-notice-seen:${id}`
const seen = id => { try { return localStorage.getItem(seenKey(id)) === '1' } catch { return false } }
const str = v => (typeof v === 'string' ? v : '')
const obj = v => (v && typeof v === 'object' && !Array.isArray(v) ? v : {})
const items = v => (Array.isArray(v) ? v : []).filter(i => i && typeof i === 'object' && typeof i.id === 'string' && i.status === 'missing')
const n = v => (typeof v === 'number' && Number.isFinite(v) ? v : 0)
const usd = v => `$${n(v).toFixed(2)}`
export const NEXT_ACTIONS = ['resume_pursuit', 'act_on_mission', 'set_mission_budget', 'set_lead_cap', 'choose_judge', 'answer_goal_check',
  'unblock_task', 'close_mission', 'fix_host', 'operator_change', 'wait', 'none']
const FIXES = ['choose_judge', 'restart_host', 'set_lead_cap']
const STATES = ['running', 'paused', 'waiting', 'off-host']

// pursuitLines: the started pursuit's lines, from the readiness document's pursuit block. Each is {id, text}.
export function pursuitLines(pursuit, t) {
  const p = obj(pursuit)
  if (p.started !== true) return []
  const out = []
  const state = STATES.includes(p.state) ? p.state : ''
  if (state) out.push({ id: 'state', text: t(`pursuitPanel.state.${state}`) + (str(p.needs) === 'you' ? ` ${t('pursuitPanel.needsYou')}` : '') })
  if (str(p.why)) out.push({ id: 'why', text: str(p.why) })
  const pr = obj(p.progress)
  if (pr.seen === true) {
    out.push({ id: 'counters', text: t('pursuitPanel.counters', { wakes: n(pr.wakes_used), wakesMax: n(pr.wakes_max), parked: n(pr.parked), parkedMax: n(pr.parked_max),
      spent: usd(pr.spent_away_usd), pct: n(pr.pct_max) }) + (n(pr.budget_usd) > 0 ? ` ${t('pursuitPanel.ofBudget', { budget: usd(pr.budget_usd) })}` : '') })
    if (str(pr.last_round)) out.push({ id: 'last-round', text: t('pursuitPanel.lastRound', { outcome: str(pr.last_round) }) })
  }
  if (NEXT_ACTIONS.includes(p.next_action)) out.push({ id: 'next', text: t(`pursuitPanel.next.${p.next_action}`) })
  return out
}

// statusLines: the always-visible lines, from the status document alone. Each is {id, text}.
export function statusLines(status, t) {
  const s = obj(status)
  if (s.error || !Object.keys(s).length) return []
  const out = []
  const pursuit = obj(obj(s.host).pursuit)
  if (s.readError) out.push({ id: 'read-error', text: t('pursuitPanel.readError') })
  else if (s.savedOperatorOff === true) out.push({ id: 'off-saved', text: t('pursuitPanel.offSaved') })
  if (s.operatorOff === true && pursuit.offSource === 'env') out.push({ id: 'off-env', text: t('pursuitPanel.offEnv') })
  if (s.operatorOff === true && pursuit.offSource === 'saved' && s.savedOperatorOff !== true && !s.readError) out.push({ id: 'off-host', text: t('pursuitPanel.offHost') })
  if (str(s.missing)) out.push({ id: 'idle', text: str(s.reason) || t('pursuitPanel.idle') })
  if (s.pendingRestart === true) out.push({ id: 'restart', text: t('pursuitPanel.restartPending') })
  return out
}

export class Boundary extends Component {
  state = { bad: false }
  static getDerivedStateFromError() { return { bad: true } }
  componentDidCatch() { /* a bad payload shows the fallback; nothing else is affected */ }
  render() { return this.state.bad ? <p className="ms-error" role="alert" data-testid="pursuit-panel-broken">{this.props.fallback}</p> : this.props.children }
}

// Fix is the control beside a missing item the app can fix itself (the CLI's action id).
function Fix({ item, busy, act, conversationId }) {
  const { t } = useTranslation()
  const [pin, setPin] = useState('')
  const [choices, setChoices] = useState(null)
  const [cap, setCap] = useState('')
  useEffect(() => {
    if (item.action !== 'choose_judge') return undefined
    let gone = false
    api.roster().then(r => { if (!gone) setChoices(modelChoices(r)) }).catch(() => { if (!gone) setChoices([]) })
    return () => { gone = true }
  }, [item.action])
  if (item.action === 'restart_host') {
    return <button type="button" className="btn btn-ghost btn-sm" data-testid="pursuit-fix-restart" disabled={busy} onClick={() => act(() => api.restartHost(), t('pursuitPanel.restarted'))}>{t('pursuitPanel.restartHost')}</button>
  }
  if (item.action === 'set_lead_cap') {
    const v = Number(cap)
    return (
      <span className="ms-panel-fix">
        <input className="ms-panel-ceiling" type="number" min="0" step="any" data-testid="pursuit-fix-cap" aria-label={t('pursuitPanel.leadCap')} placeholder={t('pursuitPanel.leadCap')} value={cap} onChange={e => setCap(e.target.value)} />
        <button type="button" className="btn btn-ghost btn-sm" data-testid="pursuit-fix-cap-set" disabled={busy || !(v > 0)} onClick={() => act(() => api.setLeadCap(conversationId, v), t('pursuitPanel.capSet'))}>{t('pursuitPanel.setLeadCap')}</button>
      </span>
    )
  }
  const list = Array.isArray(choices) ? choices.map(c => `${c.provider}/${c.model}`) : []
  return (
    <span className="ms-panel-fix">
      <input list={`pursuit-judges-${item.id}`} data-testid="pursuit-fix-judge" aria-label={t('pursuitPanel.judge')} placeholder={t('pursuitPanel.judgePlaceholder')} value={pin} onChange={e => setPin(e.target.value.trim())} />
      <datalist id={`pursuit-judges-${item.id}`}>{[...new Set(list)].slice(0, 100).map(c => <option key={c} value={c} />)}</datalist>
      <button type="button" className="btn btn-ghost btn-sm" data-testid="pursuit-fix-judge-set" disabled={busy || !/^[^/\s]+\/[^\s]+$/.test(pin)} onClick={() => act(() => api.setJudge(pin), t('pursuitPanel.judgeSet'))}>{t('pursuitPanel.setJudge')}</button>
    </span>
  )
}

function Panel({ sessionId, conversationId, pulse = 0, startedAt = 0 }) {
  const { t } = useTranslation()
  const [status, setStatus] = useState(null)
  const [ready, setReady] = useState(null)
  const [kids, setKids] = useState(null)
  const [approval, setApproval] = useState(null)
  const [ceiling, setCeiling] = useState('')
  const [hidden, setHidden] = useState(() => seen(sessionId))
  const [busy, setBusy] = useState(false)
  const [note, setNote] = useState('')
  const [done, setDone] = useState('')
  const req = useRef(0)
  const rreq = useRef(0) // the readiness alone: a pulse reads it again without dropping a full read's other documents
  const lastPulse = useRef(pulse)

  useEffect(() => { setHidden(seen(sessionId)) }, [sessionId])
  // load: the answer of an older request (the session or chat changed since, or the panel is gone) is ignored
  const load = useCallback(async () => {
    const mine = ++req.current, mineR = ++rreq.current
    const r = await Promise.all([api.hostStatus(), api.readiness(sessionId), api.childrenState(), api.chatSettings(conversationId)]).catch(() => [null, null, null, null])
    if (mine !== req.current) return
    const [s, rd, k, c] = r
    setStatus(s); setKids(k)
    if (mineR === rreq.current) setReady(rd)
    const a = obj(obj(c).settings).agent_approval ?? obj(c).agent_approval
    setApproval(typeof a === 'string' ? a : null)
  }, [sessionId, conversationId])
  useEffect(() => { load(); return () => { req.current++; rreq.current++ } }, [load, startedAt])
  useEffect(() => {
    if (lastPulse.current === pulse) return undefined
    lastPulse.current = pulse
    const mine = ++rreq.current
    api.readiness(sessionId).catch(() => null).then(rd => { if (mine === rreq.current) setReady(rd) })
    return undefined
  }, [pulse, sessionId])

  const act = async (fn, ok = '') => {
    setBusy(true); setNote(''); setDone('')
    try {
      const res = obj(await fn())
      setNote(res.error ? str(res.error) || t('pursuitPanel.failed') : '')
      setDone(res.error ? '' : ok)
      await load()
    } catch (e) { setNote(String(e?.message || e)) } finally { setBusy(false) }
  }
  const dismiss = () => { try { localStorage.setItem(seenKey(sessionId), '1') } catch { /* page preference only */ } setHidden(true) }
  const toggleChildren = async () => {
    const on = !obj(kids).missionChildrenEnabled
    if (!(await confirm(t(on ? 'pursuitPanel.confirmChildrenOn' : 'pursuitPanel.confirmChildrenOff')))) return
    act(() => api.setChildren(on))
  }
  const toggleApproval = async () => {
    const on = approval !== 'lead'
    const usd = Number(ceiling)
    if (on && !(usd > 0)) { setNote(t('pursuitPanel.needCeiling')); return }
    if (!(await confirm(t(on ? 'pursuitPanel.confirmApprovalOn' : 'pursuitPanel.confirmApprovalOff', { usd })))) return
    act(() => api.setApproval(conversationId, on, on ? usd : 0))
  }

  const lines = statusLines(status, t)
  const notice = str(obj(status).notice)
  const listed = items(obj(ready).items)
  // The CLI marks an item another listed line already covers (a host idle only for want of a judge).
  const missing = listed.filter(i => !listed.some(o => o.id === i.covered_by))
  const pursuitDoc = obj(obj(ready).pursuit)
  const notStarted = pursuitDoc.started === false
  const paused = pursuitDoc.state === 'paused'
  const plines = pursuitLines(pursuitDoc, t)
  const k = obj(kids)
  return (
    <div className="ms-pursuit ms-panel" data-testid="pursuit-panel">
      {lines.length > 0 && (
        <ul className="ms-panel-status" data-testid="pursuit-status" aria-label={t('pursuitPanel.statusLabel')}>
          {lines.map(l => <li key={l.id} data-testid={`pursuit-status-${l.id}`}>{l.text}</li>)}
        </ul>
      )}
      {notice && !hidden && (
        <div className="ms-panel-notice" data-testid="pursuit-notice" role="note" aria-label={t('pursuitPanel.noticeLabel')}>
          <p>{notice}</p>
          <button type="button" className="btn btn-ghost btn-sm" data-testid="pursuit-notice-dismiss" onClick={dismiss}>{t('pursuitPanel.gotIt')}</button>
        </div>
      )}
      {plines.length > 0 && (
        <ul className="ms-panel-status" data-testid="pursuit-state" aria-label={t('pursuitPanel.stateLabel')}>
          {plines.map(l => <li key={l.id} data-testid={`pursuit-state-${l.id}`}>{l.text}</li>)}
        </ul>
      )}
      <div className="ms-panel-row">
        {paused ? (
          <button type="button" className="btn btn-ghost btn-sm" data-testid="pursuit-resume" disabled={busy} aria-busy={busy} onClick={() => act(() => api.resume(sessionId), t('pursuitPanel.resumed'))}>
            <Play size={11} aria-hidden="true" /> {t('pursuitPanel.resume')}
          </button>
        ) : (
          <button type="button" className="btn btn-ghost btn-sm" data-testid="pursuit-pause" disabled={busy || notStarted} aria-busy={busy} title={notStarted ? t('pursuitPanel.noPursuit') : undefined} onClick={() => act(() => api.pause(sessionId), t('pursuitPanel.paused'))}>
            <Pause size={11} aria-hidden="true" /> {t('pursuitPanel.pause')}
          </button>
        )}
        {done && <span role="status" data-testid="pursuit-done">{done}</span>}
      </div>
      {(obj(ready).error || (ready !== null && !Array.isArray(obj(ready).items))) && <p data-testid="pursuit-ready-error">{t('pursuitPanel.readinessUnavailable')}</p>}
      {missing.length > 0 && (
        <div data-testid="pursuit-missing">
          <strong>{t('pursuitPanel.missingHeading')}</strong>
          <ul>{missing.map(i => (
            <li key={i.id} data-testid={`pursuit-missing-${i.id}`}>
              {str(i.detail)}
              {FIXES.includes(i.action) ? <> <Fix item={i} busy={busy} act={act} conversationId={conversationId} /></> : str(i.fix) ? <> <code>{str(i.fix)}</code></> : null}
            </li>
          ))}</ul>
        </div>
      )}
      <fieldset className="ms-panel-authority" data-testid="pursuit-authority">
        <legend>{t('pursuitPanel.authorityHeading')}</legend>
        <label className="ms-panel-check">
          <input type="checkbox" data-testid="pursuit-children" checked={!!k.missionChildrenEnabled} disabled={busy || kids === null || !!k.error || typeof k.missionChildrenEnabled !== 'boolean'} onChange={toggleChildren} /> <span>{t('pursuitPanel.children')}</span>
        </label>
        <label className="ms-panel-check">
          <input type="checkbox" data-testid="pursuit-approval" checked={approval === 'lead'} disabled={busy || approval === null} onChange={toggleApproval} /> <span>{t('pursuitPanel.approval')}</span>
        </label>
        {approval !== 'lead' && (
          <input className="ms-panel-ceiling" type="number" min="0" step="any" data-testid="pursuit-ceiling" aria-label={t('pursuitPanel.ceiling')} placeholder={t('pursuitPanel.ceiling')} value={ceiling} onChange={e => setCeiling(e.target.value)} />
        )}
      </fieldset>
      {note && <p className="ms-error" role="alert" data-testid="pursuit-note">{note}</p>}
    </div>
  )
}

export default function PursuitPanel(props) {
  const { t } = useTranslation()
  return <Boundary key={props.sessionId} fallback={t('pursuitPanel.broken')}><Panel {...props} /></Boundary>
}
