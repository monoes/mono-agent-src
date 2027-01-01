// The picture and the written steps for one grant of the desktop control step.
// The picture is decoration (the list beside it says everything): a small
// System Settings window where the helper is added and then allowed. It moves
// only when the system does not ask for reduced motion, and can be paused.
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { prefersReducedMotion } from '../scene/motion.js'

// The pane's name as System Settings shows it. grant is 'screenRecording' or
// 'control' or 'inputMonitoring'; pane is the backend's controlPane.
export function paneName(t, grant, pane) {
  if (grant === 'screenRecording') return t('onboarding.desktop.pane.screenRecording')
  if (grant === 'inputMonitoring') return t('onboarding.desktop.pane.inputMonitoring')
  switch (pane) {
    case 'accessibility': return t('onboarding.desktop.pane.accessibility')
    case 'deviceControl': return t('onboarding.desktop.pane.deviceControl')
    case 'systemOverride': return t('onboarding.desktop.pane.systemOverride')
    default: return t('onboarding.desktop.pane.unknown')
  }
}

export function openLabel(t, grant, pane) {
  if (grant === 'screenRecording') return t('onboarding.desktop.open.screenRecording')
  if (grant === 'inputMonitoring') return t('onboarding.desktop.open.inputMonitoring')
  switch (pane) {
    case 'accessibility': return t('onboarding.desktop.open.accessibility')
    case 'deviceControl': return t('onboarding.desktop.open.deviceControl')
    case 'systemOverride': return t('onboarding.desktop.open.systemOverride')
    default: return t('onboarding.desktop.open.unknown')
  }
}

function whereText(t, grant, pane) {
  if (grant === 'screenRecording') return t('onboarding.desktop.where.screenRecording')
  if (grant === 'inputMonitoring') return t('onboarding.desktop.where.inputMonitoring')
  switch (pane) {
    case 'accessibility': return t('onboarding.desktop.where.accessibility')
    case 'deviceControl': return t('onboarding.desktop.where.deviceControl')
    case 'systemOverride': return t('onboarding.desktop.where.systemOverride')
    default: return t('onboarding.desktop.where.unknown')
  }
}

export function Instructions({ grant, pane, helper }) {
  const { t } = useTranslation()
  const override = grant === 'control' && pane === 'systemOverride'
  return (
    <>
      <ol className="onb-desk-steps">
        <li>{whereText(t, grant, pane)}</li>
        <li>{t('onboarding.desktop.how.add', { helper })}</li>
        <li>{override ? t('onboarding.desktop.how.override') : t('onboarding.desktop.how.switchOn', { helper })}</li>
      </ol>
      {override && (
        <p className="onb-desk-warn">
          <b>{t('onboarding.desktop.how.notChooseApps')}</b> {t('onboarding.desktop.how.chooseAppsFix', { helper })}
        </p>
      )}
      <p className="onb-hint">{t('onboarding.desktop.how.stale', { helper })}</p>
      {grant === 'screenRecording' && <p className="onb-hint">{t('onboarding.desktop.how.reopen')}</p>}
    </>
  )
}

export function Demo({ grant, pane, helper }) {
  const { t } = useTranslation()
  const [paused, setPaused] = useState(false)
  const override = grant === 'control' && pane === 'systemOverride'
  return (
    <div className="onb-desk-figure">
      <div className={paused ? 'onb-desk-demo paused' : 'onb-desk-demo'} aria-hidden="true">
        <div className="bar"><i /><i /><i /><span>{paneName(t, grant, pane)}</span></div>
        <div className="row"><span className="app" /><span className="name">{helper}</span>{!override && <span className="switch"><i /></span>}</div>
        <div className="tools"><span className="plus">+</span><span className="keys">⌘ ⇧ G</span></div>
        {override && (
          <div className="choice">
            <span className="yes">{t('onboarding.desktop.demo.override')}</span>
            <span className="no">{t('onboarding.desktop.demo.chooseApps')}</span>
          </div>
        )}
      </div>
      {!prefersReducedMotion() && (
        <button type="button" className="onb-btn ghost sm" onClick={() => setPaused((p) => !p)}>
          {paused ? t('onboarding.desktop.demo.play') : t('onboarding.desktop.demo.pause')}
        </button>
      )}
    </div>
  )
}
