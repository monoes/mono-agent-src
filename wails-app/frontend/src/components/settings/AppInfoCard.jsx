// Settings › Application info: where the database is, whether it is
// connected, and the app version with its update check. The page reads the
// database path and status and passes them in.
import { useState, useEffect, useRef } from 'react'
import { useTranslation } from 'react-i18next'
import { GetVersion, CheckForUpdate, AppSelfUpdate, QuitApp } from '../../wailsjs/go/main/App'
import UpdateNotice from '../UpdateNotice.jsx'
import i18nOr from '../../lib/i18nOr.js'

// ── VersionRow ──────────────────────────────────────────────────────────────

function VersionRow() {
  const { t } = useTranslation()
  const [ver, setVer] = useState(null)
  const [update, setUpdate] = useState(null)
  const upToDateTimer = useRef(null)

  useEffect(() => { GetVersion().then(setVer).catch(() => {}) }, [])
  useEffect(() => () => clearTimeout(upToDateTimer.current), [])

  function check() {
    clearTimeout(upToDateTimer.current) // a stale "up to date" reset must not wipe this check
    setUpdate({ checking: true })
    CheckForUpdate().then(info => {
      if (info.error) setUpdate({ error: String(info.error?.message || info.error) })
      else if (info.update_available) setUpdate({ available: true, latest: info.latest_version })
      else { setUpdate({ upToDate: true }); upToDateTimer.current = setTimeout(() => setUpdate(null), 3000) }
    }).catch(e => setUpdate({ error: String(e) }))
  }

  function doUpdate() {
    setUpdate(u => ({ ...u, updating: true }))
    AppSelfUpdate().then(r => {
      if (r.success) setUpdate({ done: true, latest: r.new_version, notice: r.notice, noticeOpen: !!r.notice })
      else setUpdate({ error: String(r.error?.message || r.error) })
    }).catch(e => setUpdate({ error: String(e) }))
  }

  const vText = ver ? `v${ver.version.replace(/^v/, '')}` : '...'

  return (
    <div>
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
        <span style={{ fontFamily: 'var(--font-mono)', fontSize: 10, color: 'var(--text-muted)', textTransform: 'uppercase', letterSpacing: 1 }}>
          {t('ui6SetPage.version')}
        </span>
        <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
          <span style={{ fontFamily: 'var(--font-mono)', fontSize: 11, color: 'var(--text-secondary)' }}>
            MonoAgent {vText}
          </span>
          <button
            onClick={check}
            disabled={update?.checking || update?.updating}
            style={{
              background: 'rgba(0,180,216,.15)',
              color: '#00b4d8',
              border: '1px solid rgba(0,180,216,.2)',
              borderRadius: 4,
              padding: '2px 10px',
              cursor: 'pointer',
              fontFamily: 'var(--font-mono)',
              fontSize: 9,
              opacity: (update?.checking || update?.updating) ? 0.5 : 1,
            }}
          >
            {update?.checking ? t('ui6Set.update_checking') : i18nOr('ui6SetPage.check_updates')}
          </button>
        </div>
      </div>
      {update?.upToDate && (
        <div style={{ fontFamily: 'var(--font-mono)', fontSize: 10, color: '#00f5d4', marginTop: 6 }}>
          {t('ui6SetPage.on_latest')}
        </div>
      )}
      {update?.available && !update.updating && !update.done && (
        <div style={{ fontFamily: 'var(--font-mono)', fontSize: 10, marginTop: 6, display: 'flex', alignItems: 'center', gap: 8 }}>
          <span style={{ color: '#fbbf24' }}>{t('ui6SetPage.is_available', { latest: update.latest })}</span>
          <button onClick={doUpdate} style={{
            background: '#00b4d8', color: '#fff', border: 'none', borderRadius: 4,
            padding: '3px 12px', cursor: 'pointer', fontFamily: 'var(--font-mono)', fontSize: 10,
          }}>{i18nOr('ui6SetPage.install_update')}</button>
        </div>
      )}
      {update?.updating && (
        <div style={{ fontFamily: 'var(--font-mono)', fontSize: 10, color: '#00b4d8', marginTop: 6 }}>
          {t('ui6Set.update_running')}
        </div>
      )}
      {update?.done && (
        <div style={{ fontFamily: 'var(--font-mono)', fontSize: 10, color: '#00f5d4', marginTop: 6 }}>
          {i18nOr('ui6SetPage.updated_restart', { latest: update.latest })}
        </div>
      )}
      {update?.done && update.noticeOpen && (
        <UpdateNotice
          notice={update.notice}
          onRestart={() => QuitApp()}
          onLater={() => setUpdate(u => ({ ...u, noticeOpen: false }))}
          style={{ marginTop: 8 }}
        />
      )}
      {update?.error && (
        <div style={{ fontFamily: 'var(--font-mono)', fontSize: 10, color: 'var(--red)', marginTop: 6 }}>
          {update.error}
        </div>
      )}
    </div>
  )
}

export default function AppInfoCard({ dbPath, dbConnected }) {
  const { t } = useTranslation()
  return (
    <div style={{
      background: 'var(--surface)',
      border: '1px solid var(--border)',
      borderRadius: 'var(--radius-lg)',
      padding: '16px 20px',
      display: 'flex', flexDirection: 'column', gap: 14,
      marginBottom: 16,
    }}>
      {/* DB path */}
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'flex-start', gap: 16 }}>
        <span style={{ fontFamily: 'var(--font-mono)', fontSize: 10, color: 'var(--text-muted)', textTransform: 'uppercase', letterSpacing: 1, flexShrink: 0, paddingTop: 1 }}>
          {i18nOr('ui6SetPage.db_path')}
        </span>
        <span style={{ fontFamily: 'var(--font-mono)', fontSize: 11, color: 'var(--text-secondary)', wordBreak: 'break-all', textAlign: 'right' }}>
          {dbPath || '—'}
        </span>
      </div>

      {/* DB status */}
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
        <span style={{ fontFamily: 'var(--font-mono)', fontSize: 10, color: 'var(--text-muted)', textTransform: 'uppercase', letterSpacing: 1 }}>
          {t('ui6SetPage.db_status')}
        </span>
        <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
          <span style={{
            width: 7, height: 7, borderRadius: '50%',
            background: dbConnected ? 'var(--green-neon)' : 'var(--red)',
            boxShadow: dbConnected ? '0 0 5px var(--green-neon)' : 'none',
          }} />
          <span style={{ fontFamily: 'var(--font-mono)', fontSize: 11, color: dbConnected ? 'var(--green-neon)' : 'var(--red)' }}>
            {dbConnected ? t('ui6Set.status_connected') : t('ui6SetPage.disconnected')}
          </span>
        </div>
      </div>

      {/* App version + update */}
      <VersionRow />
    </div>
  )
}
