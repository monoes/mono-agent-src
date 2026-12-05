import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { clip, num } from './controlRoomModel.js'

// Where the run's finish stands (`finish` of the overview, #1835): its state, the park reason, the rubrics that wait and the
// person's next step, worded here from the CLI's ids. A finish that is not done still needs the person, so an ended run is
// never shown as merely ended. The rubrics that wait are answered here: each answer is bound to the dossier hash shown, and
// the binding asks again in a native dialog before the CLI records it. The app carries a finish the boss asked for on by
// itself, also once the rubrics are answered (`by_host`, #1861); a finish begun in the terminal is driven there, and its next
// step names the terminal (the `_terminal` wording, also for a CLI that does not say `by_host`).
// The rubrics are read again when the waiting ids or the round change (a new round may wait on the same ids with a new dossier);
// the old ones are not offered meanwhile, and the answer of an older read is dropped.
const STATES = ['quiescent', 'verifying', 'finish-parked', 'finished', 'stopped', 'unknown']
const NEXT = ['run_finish', 'answer_rubrics', 'reverify_or_stop', 'read_status']
const BY_HOST = ['run_finish', 'answer_rubrics'] // worded by who drives the finish

const nextKey = f => {
  const next = NEXT.includes(f?.next) ? f.next : ''
  return next && BY_HOST.includes(next) && f.by_host !== true ? `${next}_terminal` : next
}

export const finishPending = f => !!f && typeof f === 'object' && f.state !== 'finished' && f.state !== 'stopped'

function Rubric({ item, api, onDone }) {
  const { t } = useTranslation()
  const [note, setNote] = useState('')
  const [busy, setBusy] = useState(false)
  const [said, setSaid] = useState('')
  const answer = async approve => {
    setBusy(true); setSaid('')
    const r = await api.decideRubric(item.id, approve, item.hash, note.trim())
    setBusy(false)
    if (r?.error) { setSaid(clip(r.error, 400)); return }
    onDone()
  }
  return (
    <li className="cr-rubric" data-testid="cr-rubric">
      <strong>{clip(item.id, 12)}</strong> {clip(item.statement, 300)}
      <pre className="cr-mono cr-dossier" data-testid="cr-rubric-dossier">{clip(item.dossier, 4000)}</pre>
      <p className="cr-meta">{t('controlRoom.finish.dossierHash', { hash: clip(item.hash, 16) })}</p>
      <input type="text" maxLength={200} value={note} aria-label={t('controlRoom.finish.note')} placeholder={t('controlRoom.finish.note')} onChange={e => setNote(e.target.value)} />
      <button type="button" className="btn btn-sm" disabled={busy} data-testid="cr-rubric-approve" onClick={() => answer(true)}>{t('controlRoom.finish.approve')}</button>
      <button type="button" className="btn btn-ghost btn-sm" disabled={busy} data-testid="cr-rubric-reject" onClick={() => answer(false)}>{t('controlRoom.finish.reject')}</button>
      {said && <p className="cr-warn" role="alert">{said}</p>}
    </li>
  )
}

export default function FinishPanel({ finish, api, onChanged }) {
  const { t } = useTranslation()
  const [rubrics, setRubrics] = useState(null)
  const [error, setError] = useState('')
  const waiting = Array.isArray(finish?.rubrics_waiting) ? finish.rubrics_waiting : []
  const key = `${num(finish?.round)}:${waiting.join(',')}`
  const req = useRef(0)
  const load = useCallback(async () => {
    const mine = ++req.current
    const r = await api.rubrics()
    if (mine !== req.current) return
    if (r?.error) { setError(clip(r.error, 400)); setRubrics(null); return }
    setError('')
    setRubrics((Array.isArray(r) ? r : []).filter(i => i && typeof i.id === 'string' && typeof i.hash === 'string').slice(0, 20))
  }, [api])
  useEffect(() => {
    setRubrics(null)
    if (waiting.length && api.rubrics) load()
    return () => { req.current++ }
  }, [key, api, load]) // key stands for the round and the waiting ids
  if (!finish || typeof finish !== 'object') return null
  const state = STATES.includes(finish.state) ? finish.state : 'unknown'
  const next = NEXT.includes(finish.next) ? finish.next : ''
  const nextWords = nextKey(finish)
  return (
    <section className="cr-card" aria-label={t('controlRoom.finish.title')} data-testid="cr-finish" data-finish={state}>
      <h3>{t('controlRoom.finish.title')}</h3>
      <p className={finishPending(finish) ? 'cr-warn' : 'cr-meta'} data-testid="cr-finish-state">
        {t(`controlRoom.finish.state.${state}`)}
        {num(finish.round) > 0 ? ` ${t('controlRoom.finish.round', { n: num(finish.round) })}` : null}
        {finish.reason ? ` ${t('controlRoom.finish.reason', { reason: clip(finish.reason, 40) })}` : null}
      </p>
      {waiting.length > 0 ? <p className="cr-meta" data-testid="cr-finish-waiting">{t('controlRoom.finish.waiting', { ids: waiting.slice(0, 20).map(i => clip(i, 12)).join(', ') })}</p> : null}
      {next ? <p data-testid="cr-finish-next" data-next={next}>{t(`controlRoom.finish.next.${nextWords}`)}</p> : null}
      {error ? <p className="cr-warn" role="alert" data-testid="cr-rubrics-error">{error}</p> : null}
      {waiting.length > 0 && rubrics && rubrics.length > 0 ? (
        <ul className="cr-rubrics">{rubrics.map(i => <Rubric key={`${i.id}:${i.hash}`} item={i} api={api} onDone={() => { load(); if (onChanged) onChanged() }} />)}</ul>
      ) : null}
    </section>
  )
}
