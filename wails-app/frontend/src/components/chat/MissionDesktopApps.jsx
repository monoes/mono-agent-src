import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api } from '../../services/api.js'

const mono = 'var(--font-mono)'

// The desktop apps of a mission chat. For a chat that does not exist yet the choice is kept here and apply(id) sends it
// right after the chat is made, before its first message. The CLI decides what may change once the mission has started,
// and the desktop helper asks the person on screen for each app it does not allow yet.
export function useMissionDesktop(conversationId, mission) {
  const [apps, setApps] = useState([])
  const [error, setError] = useState('')
  const [refused, setRefused] = useState([])
  const appsRef = useRef(apps)
  appsRef.current = apps

  useEffect(() => {
    if (!conversationId || !mission) return undefined
    let live = true
    Promise.resolve().then(() => api.getChatMissionToggle(conversationId))
      .then(r => { if (live) setApps(r?.settings?.desktop_apps || []) })
      .catch(() => {})
    return () => { live = false }
  }, [conversationId, mission])

  const save = useCallback(async (id, next) => {
    setError(''); setRefused([])
    try {
      const r = await api.setMissionDesktopApps(id, next)
      setApps(next)
      setRefused(r?.refused || [])
    } catch (err) {
      setError(String(err?.message || err))
    }
  }, [])
  const set = useCallback(next => (conversationId ? save(conversationId, next) : setApps(next)), [conversationId, save])
  const apply = useCallback(id => (appsRef.current.length ? save(id, appsRef.current) : undefined), [save])
  return { apps, error, refused, set, apply }
}

export function MissionDesktopApps({ desktop, locked }) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const [running, setRunning] = useState([])
  const [busy, setBusy] = useState(false)
  const [failed, setFailed] = useState('')
  const toggleOpen = () => {
    setOpen(o => !o)
    if (open) return
    setFailed('')
    Promise.resolve().then(() => api.listDesktopApps()).then(r => setRunning(r?.apps || [])).catch(e => setFailed(String(e?.message || e)))
  }
  const toggle = name => {
    const next = desktop.apps.includes(name) ? desktop.apps.filter(a => a !== name) : [...desktop.apps, name]
    setBusy(true)
    Promise.resolve(desktop.set(next)).finally(() => setBusy(false))
  }
  // A chosen app that is not running stays listed, so it can be removed.
  const names = [...new Set([...desktop.apps, ...running.filter(a => a.access !== 'closed').map(a => a.name)])]
  const error = failed || desktop.error
  return (
    <span style={{ position: 'relative', fontFamily: mono, fontSize: 9 }}>
      <button type="button" className="btn btn-ghost btn-sm" aria-expanded={open} onClick={toggleOpen} style={{ fontFamily: mono, fontSize: 9 }}>
        {t('missionDesktop.button', { n: desktop.apps.length })}
      </button>
      {open && (
        <div role="group" aria-label={t('missionDesktop.title')} style={{
          position: 'absolute', left: 0, top: '100%', zIndex: 50, width: 260, maxHeight: 260, overflow: 'auto',
          background: 'var(--bg-card, #111)', border: '1px solid var(--border)', borderRadius: 6, padding: 8,
        }}>
          <div style={{ color: 'var(--text-muted)', marginBottom: 6 }}>{t(locked ? 'missionDesktop.lockedHint' : 'missionDesktop.hint')}</div>
          {!names.length && !error && <div>{t('missionDesktop.none')}</div>}
          {names.map(name => (
            <label key={name} style={{ display: 'flex', gap: 6 }}>
              <input type="checkbox" checked={desktop.apps.includes(name)} disabled={busy || (locked && !desktop.apps.includes(name))} onChange={() => toggle(name)} />
              {name}
            </label>
          ))}
          {desktop.refused.length > 0 && <div role="status">{t('missionDesktop.refused', { list: desktop.refused.join('; ') })}</div>}
          {error && <div role="alert" style={{ color: 'var(--red)' }}>{t('missionDesktop.failed', { error })}</div>}
        </div>
      )}
    </span>
  )
}
