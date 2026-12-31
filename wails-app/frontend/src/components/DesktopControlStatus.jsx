import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Monitor } from 'lucide-react'
import { api } from '../services/api.js'

const REFRESH_MS = 3000
const mono = 'var(--font-mono)'

// What desktop control is doing, with a Stop button that is always one click away, and the last things done. Nothing is
// shown on a machine without the desktop helper.
export default function DesktopControlStatus() {
  const { t } = useTranslation()
  const [state, setState] = useState(null)
  const [open, setOpen] = useState(false)
  const [error, setError] = useState('')
  const read = useCallback(() => Promise.resolve()
    .then(() => api.getDesktopControl())
    .then(setState)
    .catch(() => {}), [])

  useEffect(() => {
    read()
    const timer = setInterval(read, REFRESH_MS)
    return () => clearInterval(timer)
  }, [read])

  if (!state?.installed) return null
  const run = call => () => {
    setError('')
    return Promise.resolve().then(call).catch(e => setError(String(e?.message || e))).then(read)
  }
  const word = state.stopped ? 'stopped' : !state.running ? 'off' : state.holder ? 'inUse' : 'idle'
  const colour = state.stopped ? 'var(--red)' : state.holder ? '#fbbf24' : 'var(--text-muted)'
  return (
    <div data-testid="desktop-control" style={{ position: 'relative', display: 'flex', alignItems: 'center', gap: 6, fontFamily: mono, fontSize: 10 }}>
      <button type="button" className="btn btn-ghost btn-sm" aria-expanded={open} onClick={() => setOpen(o => !o)}
        style={{ fontFamily: mono, fontSize: 10, color: colour, display: 'inline-flex', alignItems: 'center', gap: 4 }}>
        <Monitor size={10} aria-hidden="true" /> {t('desktopControl.label')}: {t(`desktopControl.${word}`)}
      </button>
      {state.stopped
        ? <button type="button" className="btn btn-ghost btn-sm" onClick={run(() => api.resumeDesktopControl())} style={{ fontSize: 10 }}>{t('desktopControl.resume')}</button>
        : <button type="button" className="btn btn-ghost btn-sm" aria-label={t('desktopControl.stop')} onClick={run(() => api.stopDesktopControl())}
            style={{ fontSize: 10, color: 'var(--red)', borderColor: 'var(--red)' }}>{t('desktopControl.stopShort')}</button>}
      {error && <span role="alert" style={{ color: 'var(--red)' }}>{t('desktopControl.failed', { error })}</span>}
      {open && (
        <div role="dialog" aria-label={t('desktopControl.activity')} style={{
          position: 'absolute', right: 0, bottom: '100%', marginBottom: 4, zIndex: 50, width: 360, maxHeight: 260, overflow: 'auto',
          background: 'var(--bg-card, #111)', border: '1px solid var(--border)', borderRadius: 6, padding: 8,
        }}>
          {state.running && <div style={{ color: 'var(--text-muted)', marginBottom: 6 }}>
            {state.stopKey === 'on' ? t('desktopControl.stopKeyOn') : t('desktopControl.stopKeyOff', { why: state.stopKey })}
          </div>}
          {!state.activity?.length && <div>{t('desktopControl.none')}</div>}
          {(state.activity || []).map((a, i) => (
            <div key={`${a.time}-${i}`}>
              {new Date(a.time).toLocaleTimeString()} {a.event} {[a.data?.action, a.data?.app, a.data?.target, a.data?.state].filter(Boolean).join(' ')}
            </div>
          ))}
        </div>
      )}
    </div>
  )
}
