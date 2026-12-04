import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { BellRing, ExternalLink } from 'lucide-react'
import { personItemsApi } from '../../services/personItems.js'
import { NEXT_ACTIONS } from './mission/PursuitPanel.jsx'
import './personitem.css'

// A mission pursuit that waits for the person (item kind pursuit_waiting, #1833): the mission's title, why it waits and what they
// can do, as the CLI wrote them. When the goal check's rubric criteria wait for their answers (waiting goal-answer with a checkId)
// the card shows the check: the rubric criteria in the person's own words, what the host measured, the checker's verdict and the
// notice of a check that ran unconfined. Each yes or no is one call per criterion, bound to the dossier hash shown; the binding
// asks the person in a native dialog before the CLI records it. The next step is worded here from the CLI's nextAction id, as the
// pursuit panel words it (its terminal line only for an older CLI that sends no id).
const s = (v, n = 400) => { const x = typeof v === 'string' ? v : ''; return x.length > n ? x.slice(0, n - 1) + '…' : x }
// NOTE_MAX_BYTES is the CLI's cap on a note (UTF-8 bytes); capBytes keeps the longest run of whole characters that fits.
const NOTE_MAX_BYTES = 500
const enc = new TextEncoder()
const capBytes = (v, max) => {
  let out = '', n = 0
  for (const ch of v) {
    n += enc.encode(ch).length
    if (n > max) break
    out += ch
  }
  return out
}

function GoalCheck({ item, api, onAnswered }) {
  const { t } = useTranslation()
  const [doc, setDoc] = useState(null)
  const [note, setNote] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const load = useCallback(async () => {
    const r = await api.goalCheck(item.sessionId)
    if (r?.error) { setError(String(r.error)); return }
    setDoc(r)
  }, [api, item.sessionId])
  useEffect(() => { load() }, [load, item.checkId])
  const check = doc?.check
  if (!check) return error ? <div className="pi-error" role="alert">{t('personItem.failed', { error })}</div> : null
  const stale = check.id !== item.checkId
  const answer = async (criterion, yes) => {
    setBusy(true); setError('')
    const r = await api.goalAnswer(item.sessionId, check.id, criterion, yes, note.trim(), check.dossier)
    setBusy(false)
    if (r?.error) { setError(String(r.error)); return }
    await load()
    if (onAnswered) onAnswered()
  }
  const rubric = Array.isArray(check.rubric) ? check.rubric.slice(0, 30) : []
  const results = Array.isArray(check.results) ? check.results.slice(0, 30) : []
  return (
    <div className="pi-plan" data-testid="goal-check" data-check={check.id}>
      <div className="pi-why-head">{t('personItem.goalCheck', { id: check.id })}</div>
      {doc.notice && <div className="pi-error" role="alert" data-testid="goal-check-notice">{s(doc.notice, 600)}</div>}
      {stale && <div className="pi-note" role="status">{t('personItem.goalCheckMoved')}</div>}
      {results.length > 0 && (
        <ul data-testid="goal-check-results">{results.map(r => (
          <li key={r.criterion}><strong>{s(r.criterion, 12)}</strong> [{s(r.kind, 16)}] {s(r.result, 24)}{r.kind !== 'file' ? `, ${t('personItem.exitCode', { code: Number(r.exit_code) || 0 })}` : ''}</li>
        ))}</ul>
      )}
      <p className="pi-task-line" data-testid="goal-check-verdict">{t('personItem.checkerVerdict', { verdict: s(check.reviewer_verdict, 24) || '-' })}{check.reviewer_reason ? ` (${s(check.reviewer_reason, 200)})` : ''}</p>
      <ol>{rubric.map(l => (
        <li key={l.criterion} data-testid="goal-check-rubric">
          <strong>{s(l.criterion, 12)}</strong> {s(l.spec, 600)}
          {l.answer
            ? <span className="pi-task-line"> {t('personItem.answered', { answer: s(l.answer, 8) })}</span>
            : !stale && (
              <span className="pi-actions">
                <button type="button" className="btn btn-primary btn-sm" disabled={busy} data-testid={`goal-yes-${l.criterion}`} onClick={() => answer(l.criterion, true)}>{t('personItem.goalYes')}</button>
                <button type="button" className="btn btn-ghost btn-sm" disabled={busy} data-testid={`goal-no-${l.criterion}`} onClick={() => answer(l.criterion, false)}>{t('personItem.goalNo')}</button>
              </span>
            )}
        </li>
      ))}</ol>
      <label className="pi-field">
        <span>{t('personItem.goalNote')}</span>
        <input type="text" maxLength={500} value={note} disabled={busy} onChange={e => setNote(capBytes(e.target.value, NOTE_MAX_BYTES))} />
      </label>
      {error && <div className="pi-error" role="alert">{t('personItem.failed', { error })}</div>}
    </div>
  )
}

export function PursuitWaitCard({ item, onOpenAgent = null, onAnswered = null, api = personItemsApi }) {
  const { t } = useTranslation()
  const title = s(item.title, 120) || `#${item.sessionId}`
  return (
    <section className="pi-card" role="group" aria-label={t('personItem.pursuitWaitLabel', { title })} data-testid="pursuit-wait-card" data-waiting={s(item.waiting, 40)}>
      <header className="pi-head">
        <BellRing size={12} aria-hidden="true" />
        <span className="pi-head-title">{t('personItem.pursuitWaitHeading')}</span>
      </header>
      <h3 className="pi-title">{title}</h3>
      {item.waitingWhy && <p className="pi-goal" data-testid="pursuit-wait-why">{s(item.waitingWhy, 600)}</p>}
      {NEXT_ACTIONS.includes(item.nextAction)
        ? <p className="pi-task-line" data-testid="pursuit-wait-next">{t(`pursuitPanel.next.${item.nextAction}`)}</p>
        : item.next && <p className="pi-task-line" data-testid="pursuit-wait-next">{t('personItem.next', { next: s(item.next, 600) })}</p>}
      {item.waiting === 'goal-answer' && item.checkId > 0 && item.sessionId > 0 && <GoalCheck item={item} api={api} onAnswered={onAnswered} />}
      {onOpenAgent && (item.conversationId || item.leadConversationId) && (
        <div className="pi-actions">
          <button type="button" className="btn btn-ghost btn-sm pi-open" onClick={() => onOpenAgent({ ...item, conversationId: item.conversationId || item.leadConversationId })}>
            <ExternalLink size={11} aria-hidden="true" /> {t('personItem.openAgent')}
          </button>
        </div>
      )}
    </section>
  )
}
