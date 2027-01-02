// Step "Let agents use your Mac" (shown only when the desktop control helper
// is installed): the helper's two macOS permissions, Screen Recording then
// control of the Mac. The status is the helper's own answer
// (GetDesktopPermissions), read every DESKTOP_POLL_MS until both are granted:
// the step moves to the next permission by itself. Anything not read is
// "can't check", never granted.
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { onboarding } from '../../services/onboarding.js'
import { callStep } from '../callStep.js'
import { Problem } from './StepProblem.jsx'
import { CopyButton } from './BrowserGuide.jsx'
import { Demo, Instructions, openLabel } from './DesktopGuide.jsx'
import './DesktopControl.css'

export const DESKTOP_POLL_MS = 2000
const REQUIRED = ['screenRecording', 'control']
// Input Monitoring is for stopping with Esc twice: asked last, never blocking.
const GRANTS = [...REQUIRED, 'inputMonitoring']

export default function DesktopControl({ reload, setCanContinue }) {
  const { t } = useTranslation()
  const [perms, setPerms] = useState(null)
  const [readErr, setReadErr] = useState(null)
  const [actionErr, setActionErr] = useState(null)
  const [everything, setEverything] = useState(false)
  const [installing, setInstalling] = useState(false)
  // Bumped after an install, to start reading the new helper.
  const [round, setRound] = useState(0)
  const reloadRef = useRef(reload)
  reloadRef.current = reload

  const installed = !perms || perms.installed
  const locked = !!perms?.screenLocked
  const ready = !!perms && REQUIRED.every((g) => perms[g] === 'granted')
  const allGranted = !!perms && GRANTS.every((g) => perms[g] === 'granted')
  // With no helper there is nothing to wait for.
  useEffect(() => { setCanContinue(ready || !installed) }, [ready, installed, setCanContinue])
  // The step is recorded once the two it needs are there.
  useEffect(() => { if (ready) reloadRef.current() }, [ready])

  // The next read is scheduled only after the previous answer.
  useEffect(() => {
    let live = true
    let timer
    const read = async () => {
      const r = await callStep(() => onboarding.desktopPermissions())
      if (!live) return
      setReadErr(r.ok ? null : r)
      if (r.ok) {
        setPerms(r.value)
        if (GRANTS.every((g) => r.value[g] === 'granted')) return
        if (!r.value.installed) return
      } else {
        setPerms((p) => p && { ...p, screenLocked: false, screenRecording: 'unknown', control: 'unknown', inputMonitoring: 'unknown', statusError: '' })
        if (r.loginRequired) return
      }
      timer = setTimeout(read, DESKTOP_POLL_MS)
    }
    read()
    return () => { live = false; clearTimeout(timer) }
  }, [round])

  const act = async (call) => {
    setActionErr(null)
    const r = await callStep(call)
    if (!r.ok) setActionErr(r)
  }

  const install = async () => {
    setInstalling(true)
    setActionErr(null)
    // An update never widens the rules: everything is only for a first install.
    const r = await callStep(() => onboarding.installDesktopHelper(!perms.installed && everything))
    setInstalling(false)
    if (r.ok) { setPerms(null); setRound((n) => n + 1) } else setActionErr(r)
  }

  const current = GRANTS.find((g) => perms?.[g] !== 'granted')
  const helper = perms?.helperName || t('onboarding.desktop.helper')
  const grantName = (g) => {
    if (g === 'screenRecording') return t('onboarding.desktop.grant.screenRecording')
    if (g === 'inputMonitoring') return t('onboarding.desktop.grant.inputMonitoring')
    return t('onboarding.desktop.grant.control')
  }

  // Once the user has asked for it, the card and the pane follow the step from
  // one permission to the next, and the card goes when there is none left.
  const [guided, setGuided] = useState(false)
  const showCard = async (grant) => {
    setActionErr(null)
    const override = grant === 'control' && perms?.controlPane === 'systemOverride'
    let r = await callStep(() => onboarding.openDesktopPane(grant))
    if (r.ok) {
      r = await callStep(() => onboarding.showDesktopGuide(
        t('onboarding.desktop.guide.title', { name: grantName(grant) }),
        override ? t('onboarding.desktop.guide.override') : t('onboarding.desktop.guide.body'),
        t('onboarding.desktop.guide.chip'),
      ))
    }
    if (!r.ok) setActionErr(r)
  }
  const shown = useRef(null)
  const following = guided && !locked ? current : undefined
  useEffect(() => {
    if (!guided) return
    if (!following) { shown.current = null; callStep(() => onboarding.closeDesktopGuide()); return }
    if (shown.current !== following) { shown.current = following; showCard(following) }
  }, [guided, following])
  const guidedRef = useRef(false)
  guidedRef.current = guided
  useEffect(() => () => { if (guidedRef.current) callStep(() => onboarding.closeDesktopGuide()) }, [])
  const stateName = (s) => {
    if (s === 'granted') return t('onboarding.desktop.state.granted')
    if (s === 'missing') return t('onboarding.desktop.state.missing')
    return t('onboarding.desktop.state.unknown')
  }

  return (
    <div className="onb-desktop">
      <p className="onb-lead">{t('onboarding.desktop.lead')}</p>
      <p className="onb-desk-warn"><b>{t('onboarding.desktop.power')}</b> {t('onboarding.desktop.powerDetail')}</p>
      {perms?.preview && <p className="onb-hint">{t('onboarding.desktop.preview')}</p>}
      <Problem r={readErr} />
      {!perms && !readErr && (
        <p className="onb-desk-busy" role="status"><span className="onb-spinner" aria-hidden="true" />{t('onboarding.desktop.checking')}</p>
      )}
      {!installed && !perms.bundled && <p role="status">{t('onboarding.desktop.notInstalled')}</p>}
      {!installed && perms.bundled && (
        <section className="onb-card">
          <h2 className="onb-h2">{t('onboarding.desktop.install.title')}</h2>
          <p>{t('onboarding.desktop.install.body')}</p>
          <label className="onb-desk-every">
            <input type="checkbox" checked={everything} onChange={(e) => setEverything(e.target.checked)} />
            <span>{t('onboarding.desktop.install.everything')}</span>
          </label>
          {everything && <p className="onb-desk-warn" role="alert">{t('onboarding.desktop.install.everythingWarn')}</p>}
          <div className="onb-desk-actions">
            <button type="button" className="onb-btn" disabled={installing} onClick={install}>
              {installing ? t('onboarding.desktop.install.busy') : t('onboarding.desktop.install.button')}
            </button>
          </div>
          <Problem r={actionErr} />
        </section>
      )}

      {perms && installed && perms.outdated && (
        <section className="onb-card">
          <h2 className="onb-h2">{t('onboarding.desktop.update.title')}</h2>
          <p>{t('onboarding.desktop.update.body')}</p>
          <div className="onb-desk-actions">
            <button type="button" className="onb-btn" disabled={installing} onClick={install}>
              {installing ? t('onboarding.desktop.update.busy') : t('onboarding.desktop.update.button')}
            </button>
          </div>
          <Problem r={actionErr} />
        </section>
      )}

      {perms && installed && locked && (
        <div className="onb-card onb-desk-locked" role="status">
          <h2 className="onb-h2">{t('onboarding.desktop.locked.title')}</h2>
          <p>{t('onboarding.desktop.locked.body')}</p>
        </div>
      )}

      {perms && installed && !locked && (
        <>
          <ul className="onb-rows onb-desk-grants" aria-label={t('onboarding.desktop.grants')}>
            {GRANTS.map((g) => (
              <li key={g} data-grant={g} aria-current={g === current ? 'step' : undefined}
                className={perms[g] === 'granted' ? 'onb-row ok' : g === current ? 'onb-row busy' : 'onb-row'}>
                <div className="onb-row-t"><b>{grantName(g)}</b></div>
                <span className="onb-row-st">{stateName(perms[g])}</span>
              </li>
            ))}
          </ul>
          {perms.statusError && <p className="onb-error" role="alert">{t('onboarding.desktop.noAnswer', { error: perms.statusError })}</p>}

          {current && (
            <section className="onb-desk-now" aria-label={grantName(current)}>
              <Instructions grant={current} pane={perms.controlPane} helper={helper} />
              <div className="onb-desk-actions">
                <button type="button" className="onb-btn" onClick={() => { shown.current = current; setGuided(true); showCard(current) }}>
                  {openLabel(t, current, perms.controlPane)}
                </button>
                <button type="button" className="onb-btn ghost" onClick={() => act(() => onboarding.revealDesktopHelper())}>
                  {t('onboarding.desktop.reveal')}
                </button>
                <button type="button" className="onb-btn ghost" onClick={() => act(() => onboarding.restartDesktopHelper())}>
                  {t('onboarding.desktop.restart')}
                </button>
              </div>
              <p className="onb-desk-path">
                <code>{perms.helperPath}</code>
                <CopyButton text={perms.helperPath} label={t('onboarding.desktop.copyPath')} />
              </p>
              <Problem r={actionErr} />
              <Demo key={current} grant={current} pane={perms.controlPane} helper={helper} />
              <p className="onb-desk-busy" role="status"><span className="onb-spinner" aria-hidden="true" />{t('onboarding.desktop.waiting', { name: grantName(current) })}</p>
            </section>
          )}
          {ready && !allGranted && <p className="onb-desk-done" role="status">{t('onboarding.desktop.ready')}</p>}
          {allGranted && <p className="onb-desk-done" role="status">{t('onboarding.desktop.done')}</p>}
        </>
      )}
    </div>
  )
}
