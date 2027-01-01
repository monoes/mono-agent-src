// "Finish setting up": the onboarding steps still skipped or not done, at the
// top of the dashboard. Each row reopens the onboarding at its step
// (OnboardingContext). The rows come from the full state read, made once per
// app session and kept in setupSession.js: read when the card first shows,
// again when the answer goes stale (the onboarding closed, monomind turned
// on: at once if the card is on screen, else the next time it shows), or on
// the card's refresh; never once the card is hidden, and not again while the
// last read left nothing to do. The result stays local, so a read never re-renders the
// app. Welcome and You're set are never rows: they are not setup left to do.
// Hiding it is the dashboard's (hidden, onDismiss): it remembers it with
// getStarted.js, under the key the old Get started checklist used, and can
// show the card again.
import { useCallback, useContext, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Circle, RefreshCw, Rocket, X } from 'lucide-react'
import { OnboardingContext } from '../../onboarding/onboardingContext.js'
import { stepsFor, statusesOf, railLabel } from '../../onboarding/steps.js'
import { setupSnapshot, readSetupState, onSetupStale } from './setupSession.js'

const setupSteps = (state) => stepsFor('full', state).filter(s => s.id !== 'welcome' && s.id !== 'finish').map(s => s.id)

export default function FinishSetupCard({ isActive = true, hidden = false, onDismiss }) {
  const { t } = useTranslation()
  const { openOnboarding } = useContext(OnboardingContext)
  const [snap, setSnap] = useState(setupSnapshot)
  const [opening, setOpening] = useState('')
  const [refreshing, setRefreshing] = useState(false)
  const read = useCallback(async () => {
    const r = await readSetupState()
    if (r.ok) setSnap(setupSnapshot())
    else console.error('finish-setup card: onboarding state', r.message) // the card stays as it was
  }, [])
  // read when there is no answer that still stands (first show; after the onboarding was opened)
  useEffect(() => { if (!hidden && !setupSnapshot().fresh) read() }, [hidden, read])
  const wasActive = useRef(isActive)
  useEffect(() => {
    const back = isActive && !wasActive.current
    wasActive.current = isActive
    if (back && !hidden && !setupSnapshot().fresh) read()
  }, [isActive, hidden, read])
  // the answer went stale while the card is on screen (the onboarding closed over the dashboard)
  const onScreen = useRef(false)
  onScreen.current = isActive && !hidden
  useEffect(() => onSetupStale(() => { if (onScreen.current) read() }), [read])

  const state = snap.state
  if (hidden || !state) return null
  const statuses = statusesOf(state)
  const setup = setupSteps(state)
  const left = setup.filter(id => statuses[id] !== 'done')
  if (left.length === 0) return null

  const open = async (id) => {
    if (opening) return
    setOpening(id)
    // no stale mark here: the gate marks it when the onboarding closes
    try { await openOnboarding(id) } finally { setOpening('') }
  }
  const dismiss = () => onDismiss?.()
  const refresh = async () => {
    if (refreshing) return
    setRefreshing(true)
    try { await read() } finally { setRefreshing(false) }
  }

  return (
    <div className="card" data-testid="finish-setup" style={{ marginBottom: 16 }}>
      <div className="section-header">
        <div className="section-title"><Rocket size={12} /> {t('onboarding.finishCard.title')}</div>
        <span style={{ fontFamily: 'var(--font-mono)', fontSize: 10.5, color: 'var(--text-muted)', marginLeft: 'auto', marginRight: 6 }}>
          {t('onboarding.finishCard.progress', { done: setup.length - left.length, total: setup.length })}
        </span>
        <button className="btn btn-ghost btn-icon" onClick={refresh} disabled={refreshing}
          aria-label={t('onboarding.finishCard.refresh')} title={t('onboarding.finishCard.refresh')}>
          <RefreshCw size={12} style={{ animation: refreshing ? 'spin 0.7s linear infinite' : 'none' }} />
        </button>
        <button className="btn btn-ghost btn-icon" onClick={dismiss} aria-label={t('onboarding.finishCard.dismiss')} title={t('onboarding.finishCard.dismiss')}>
          <X size={13} />
        </button>
      </div>
      <ol aria-label={t('onboarding.finishCard.title')} style={{ listStyle: 'none', margin: 0, padding: 0, display: 'flex', flexDirection: 'column', gap: 2 }}>
        {left.map(id => (
          <li key={id} style={{ display: 'flex', alignItems: 'center', gap: 10, padding: '8px 4px', borderTop: '1px solid var(--border-dim)' }}>
            <Circle size={15} aria-hidden="true" style={{ color: 'var(--text-dim)', flexShrink: 0 }} />
            <div style={{ flex: 1, minWidth: 0, fontSize: 12.5, color: 'var(--text)' }}>
              {railLabel(t, id)}
              <span style={{ marginLeft: 8, fontFamily: 'var(--font-mono)', fontSize: 10, color: 'var(--text-muted)' }}>
                {statuses[id] === 'skipped' ? t('onboarding.finishCard.skipped') : t('onboarding.finishCard.notDone')}
              </span>
            </div>
            <button className="btn btn-sm btn-secondary" disabled={!!opening} onClick={() => open(id)}
              aria-label={t('onboarding.finishCard.openStep', { name: railLabel(t, id) })}>
              {t('onboarding.finishCard.open')}
            </button>
          </li>
        ))}
      </ol>
    </div>
  )
}
