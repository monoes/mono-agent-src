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
const GRANTS = ['screenRecording', 'control']

export default function DesktopControl({ reload, setCanContinue }) {
  const { t } = useTranslation()
  const [perms, setPerms] = useState(null)
  const [readErr, setReadErr] = useState(null)
  const [actionErr, setActionErr] = useState(null)
  const reloadRef = useRef(reload)
  reloadRef.current = reload

  const installed = !perms || perms.installed
  const locked = !!perms?.screenLocked
  const allGranted = !!perms && GRANTS.every((g) => perms[g] === 'granted')
  // With no helper there is nothing to wait for.
  useEffect(() => { setCanContinue(allGranted || !installed) }, [allGranted, installed, setCanContinue])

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
        if (GRANTS.every((g) => r.value[g] === 'granted')) { reloadRef.current(); return }
        if (!r.value.installed) return
      } else {
        setPerms((p) => p && { ...p, screenLocked: false, screenRecording: 'unknown', control: 'unknown', statusError: '' })
        if (r.loginRequired) return
      }
      timer = setTimeout(read, DESKTOP_POLL_MS)
    }
    read()
    return () => { live = false; clearTimeout(timer) }
  }, [])

  const act = async (call) => {
    setActionErr(null)
    const r = await callStep(call)
    if (!r.ok) setActionErr(r)
  }

  const current = GRANTS.find((g) => perms?.[g] !== 'granted')
  const helper = perms?.helperName || t('onboarding.desktop.helper')
  const grantName = (g) => (g === 'screenRecording' ? t('onboarding.desktop.grant.screenRecording') : t('onboarding.desktop.grant.control'))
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
      {!installed && <p role="status">{t('onboarding.desktop.notInstalled')}</p>}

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
                <button type="button" className="onb-btn" onClick={() => act(() => onboarding.openDesktopPane(current))}>
                  {openLabel(t, current, perms.controlPane)}
                </button>
                <button type="button" className="onb-btn ghost" onClick={() => act(() => onboarding.revealDesktopHelper())}>
                  {t('onboarding.desktop.reveal')}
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
          {allGranted && <p className="onb-desk-done" role="status">{t('onboarding.desktop.done')}</p>}
        </>
      )}
    </div>
  )
}
