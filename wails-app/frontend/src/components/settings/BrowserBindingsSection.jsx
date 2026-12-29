import { useState, useEffect, useCallback, useRef } from 'react'
import { useTranslation } from 'react-i18next'
import { GetBrowsers, AssignBrowser, AllowBrowserProfiles, RevokeBrowser, GetProfiles, GetExtensionStatus } from '../../wailsjs/go/main/App'
import { bridgeState } from '../../pages/dashboard/getStarted.js'
import { usePairExtension, PairButton, PairResult } from './PairBrowser.jsx'
import BrowserAccess from './BrowserAccess.jsx'
import i18nOr from '../../lib/i18nOr.js'

// Which browser each MonoAgent profile's automations run in. One row per
// profile; any number of profiles may pick the same browser. Everything goes
// through `monoagentcli extension browsers|assign` (app_browsers.go). The
// binding lives in each browser's extension; this only asks it to change.
// Below the profiles, each paired browser's access: which profiles it may run
// at all (BrowserAccess.jsx). Assigning a browser here also allows it.

const mono = 'var(--font-mono)'
const card = {
  background: 'var(--surface)', border: '1px solid var(--border)', borderRadius: 'var(--radius-lg)',
  padding: '16px 20px', display: 'flex', flexDirection: 'column', gap: 14, marginBottom: 16,
}
const label = { fontFamily: mono, fontSize: 10, color: 'var(--text-muted)', textTransform: 'uppercase', letterSpacing: 1 }
const hint = { fontFamily: 'var(--font-body)', fontSize: 10.5, color: 'var(--text-muted)', lineHeight: 1.5 }
const errText = { fontFamily: mono, fontSize: 10.5, color: 'var(--red)', lineHeight: 1.5, wordBreak: 'break-word' }
const warnText = { fontFamily: 'var(--font-body)', fontSize: 10.5, color: 'var(--yellow)', lineHeight: 1.5 }
const row = { display: 'flex', alignItems: 'center', gap: 12, borderTop: '1px solid var(--border)', paddingTop: 10 }
const name = { fontFamily: 'var(--font-body)', fontSize: 12.5, color: 'var(--text)' }
// The look comes from the global `select` rule in index.css (dark,
// cyan chevron, dimmed when disabled); only layout goes inline.
const selectStyle = { minWidth: 180 }

export const BROWSERS_POLL_MS = 10000

// The profiles a browser runs. An older CLI reports only the first one.
const profileIdsOf = (b) => b.profile_ids || (b.profile_id ? [b.profile_id] : [])
const browserTitle = (b) => `${b.label || i18nOr('ui6SetBrowser.browser')} · ${b.instance.slice(0, 8)}`

const errMsg = (e) => String(e?.message || e || i18nOr('ui6SetCoder.unknown_error'))

// unpaired: whether `extension status` says the bridge turns this client or
// the extension away. Asked only when the browser list failed or came back
// empty, so a working setup costs no extra CLI call.
async function readUnpaired() {
  try {
    return bridgeState(null, JSON.parse(await GetExtensionStatus())) === 'unpaired'
  } catch {
    return false
  }
}

export default function BrowserBindingsSection() {
  const [report, setReport] = useState(null)
  const [profiles, setProfiles] = useState([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState('')
  const [unpaired, setUnpaired] = useState(false)
  const { t } = useTranslation()
  const pairing = usePairExtension()
  const loadSeq = useRef(0)

  const load = useCallback(async () => {
    const seq = ++loadSeq.current
    try {
      const [r, p] = await Promise.all([GetBrowsers(), GetProfiles()])
      if (seq !== loadSeq.current) return
      const isUnpaired = r?.running && !(r.browsers || []).length ? await readUnpaired() : false
      if (seq !== loadSeq.current) return
      setReport(r)
      setProfiles(p || [])
      setError('')
      setUnpaired(isUnpaired)
    } catch (e) {
      if (seq !== loadSeq.current) return
      const isUnpaired = await readUnpaired()
      if (seq !== loadSeq.current) return
      setError(errMsg(e))
      setUnpaired(isUnpaired)
    } finally {
      if (seq === loadSeq.current) setLoading(false)
    }
  }, [])
  useEffect(() => {
    load()
    return () => { ++loadSeq.current }
  }, [load])

  // A binding can change outside this section (the extension's side panel,
  // `monoagentcli extension bind`). Re-read on window focus, and every
  // 10 s while the section is actually on screen: the app keeps pages
  // mounted behind display:none, where polling would only spawn CLIs.
  const cardRef = useRef(null)
  useEffect(() => {
    const onFocus = () => load()
    window.addEventListener('focus', onFocus)
    const id = setInterval(() => { if (cardRef.current?.offsetParent) load() }, BROWSERS_POLL_MS)
    return () => { window.removeEventListener('focus', onFocus); clearInterval(id) }
  }, [load])

  // Re-reads after a failure too: part of the change may have been made.
  const change = async (key, call) => {
    setBusy(key)
    let failed = ''
    try {
      await call()
    } catch (e) {
      failed = errMsg(e)
    }
    await load()
    if (failed) setError(failed)
    setBusy('')
  }
  const assign = (profileId, instance) => change(profileId, () => AssignBrowser(profileId, instance))

  const browsers = report?.browsers || []
  const paired = report?.paired || []
  const away = paired.filter((p) => !browsers.some((b) => b.paired_id === p.id))
  const access = (pairedId, row, title, running) => (
    <BrowserAccess
      key={pairedId}
      access={{ paired_id: pairedId, restricted: row.restricted, allowed_profiles: row.allowed_profiles }}
      title={title}
      pairedLabel={paired.find((p) => p.id === pairedId)?.label || row.label}
      running={running}
      profiles={profiles}
      disabled={busy !== ''}
      onAllow={(ids, any) => change(pairedId, () => AllowBrowserProfiles(pairedId, ids, any))}
      onRevoke={() => change(pairedId, () => RevokeBrowser(pairedId))}
    />
  )
  // The browser a profile shows as: the first (newest) that runs it.
  const runners = (profileId) => browsers.filter((b) => profileIdsOf(b).includes(profileId))
  return (
    <div ref={cardRef} style={card} data-testid="browser-bindings">
      <div style={label}>{i18nOr('ui6SetBrowser.browsers')}</div>
      <div style={hint}>
        {i18nOr('ui6SetBrowser.share')}
      </div>
      {unpaired && (
        <div data-testid="browser-unpaired" style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
          <div style={{ display: 'flex', alignItems: 'center', gap: 12 }}>
            <div style={{ flex: 1, minWidth: 0 }}>
              <div style={name}>{t('settings.browsers.notPaired')}</div>
              <div style={hint}>{t('settings.browsers.notPairedWhy')}</div>
            </div>
            <PairButton pair={pairing.pair} busy={pairing.busy} />
          </div>
          <PairResult result={pairing.result} />
          {error && (
            <details style={hint}>
              <summary style={{ cursor: 'pointer' }}>{t('settings.browsers.details')}</summary>
              <span style={{ fontFamily: mono }}>{error}</span>
            </details>
          )}
        </div>
      )}
      {loading && !report && !error && <div role="status" style={hint}>{t('settings.browsers.loading')}</div>}
      {error && !unpaired && (
        <div style={{ ...errText, display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 10 }} role="alert">
          <span>{error}</span>
          <button type="button" className="btn btn-secondary btn-sm" onClick={load}>{t('settings.browsers.retry')}</button>
        </div>
      )}
      {report && !report.running && <div style={hint}>{report.hint || i18nOr('ui6SetBrowser.no_bridge')}</div>}
      {report?.running && report.hint && <div style={warnText}>{report.hint}</div>}
      {report?.running && !report.hint && !unpaired && browsers.length === 0 && (
        <div style={hint}>{i18nOr('ui6SetBrowser.no_browser')}</div>
      )}
      {profiles.map((p) => {
        const using = runners(p.id)
        return (
          <div key={p.id} data-profile={p.id} style={row}>
            <div style={{ flex: 1, minWidth: 0 }}>
              <div style={name}>{p.name}{p.is_active ? ` ${i18nOr('ui6SetBrowser.active')}` : ''}</div>
              {using.length > 1 && (
                <div style={warnText}>{i18nOr('ui6SetBrowser.many')}</div>
              )}
            </div>
            <select
              aria-label={i18nOr('ui6SetBrowser.browser_for', { name: p.name })}
              value={using[0]?.instance || ''}
              disabled={busy !== '' || browsers.length === 0}
              onChange={(e) => assign(p.id, e.target.value)}
              style={selectStyle}
            >
              <option value="">{i18nOr('ui6SetBrowser.any')}</option>
              {browsers.map((b) => (
                <option key={b.instance} value={b.instance} disabled={b.legacy}>
                  {browserTitle(b)}{b.legacy ? ` ${i18nOr('ui6SetBrowser.too_old')}` : ''}
                </option>
              ))}
            </select>
          </div>
        )
      })}
      {report?.paired_error && (
        <div style={errText} role="alert">{i18nOr('ui6SetBrowser.access_unread', { error: report.paired_error })}</div>
      )}
      {(browsers.length > 0 || away.length > 0) && (
        <div style={{ ...row, flexDirection: 'column', alignItems: 'stretch', gap: 12 }}>
          {paired.length > 0 && <div style={hint}>{i18nOr('ui6SetBrowser.access_about')}</div>}
          {browsers.map((b) => {
            const n = profileIdsOf(b).length
            return (
              <div key={b.instance} data-browser={b.instance} style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
                <div style={hint}>
                  {browserTitle(b)}{b.version ? ` · ${i18nOr('ui6SetBrowser.extension_version', { version: b.version })}` : ''}
                  {': '}
                  {b.legacy
                    ? i18nOr('ui6SetBrowser.legacy')
                    : n === 0
                      ? i18nOr('ui6SetBrowser.no_own')
                      : i18nOr('ui6SetBrowser.uses', { count: n })}
                </div>
                {b.paired_id
                  ? access(b.paired_id, b, browserTitle(b), profileIdsOf(b))
                  : b.paired_id === '' && !report.paired_error && <div style={hint}>{i18nOr('ui6SetBrowser.no_record')}</div>}
              </div>
            )
          })}
          {away.map((p) => {
            const title = `${p.label || i18nOr('ui6SetBrowser.browser')} · ${(p.instance || p.id).slice(0, 8)}`
            return (
              <div key={p.id} data-away={p.id} style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
                {/* Without an instance id nobody can tell whether it is one of those above. */}
                <div style={hint}>{title}{p.instance ? `: ${i18nOr('ui6SetBrowser.not_connected')}` : ''}</div>
                {access(p.id, p, title, [])}
              </div>
            )
          })}
        </div>
      )}
    </div>
  )
}
