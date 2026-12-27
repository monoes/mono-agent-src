import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { confirm } from '../ConfirmDialog.jsx'
import i18nOr from '../../lib/i18nOr.js'

// Which profiles one paired browser may run (`extension browsers allow`), and
// revoking its pairing (`extension browsers revoke`). Part of Settings →
// Browsers; the section owns the calls and re-reads the list after each one.

const hint = { fontFamily: 'var(--font-body)', fontSize: 10.5, color: 'var(--text-muted)', lineHeight: 1.5 }
const line = { display: 'flex', alignItems: 'center', flexWrap: 'wrap', gap: 10 }
const check = { ...hint, display: 'inline-flex', alignItems: 'center', gap: 5, color: 'var(--text)' }

// access: {paired_id, restricted, allowed_profiles}; running: the profile ids
// this browser is assigned to now.
export default function BrowserAccess({ access, title, pairedLabel, running, profiles, disabled, onAllow, onRevoke }) {
  useTranslation() // render again on a language change
  // "Specific" with nothing ticked is stored as "none", so that choice is only
  // kept here until the first profile is ticked.
  const [picking, setPicking] = useState(false)
  // A profile deleted since it was allowed is neither shown nor sent back.
  const allowed = (access.allowed_profiles || []).filter((id) => profiles.some((p) => p.id === id))
  const stored = !access.restricted ? 'any' : allowed.length ? 'specific' : 'none'
  const mode = picking ? 'specific' : stored

  // An assigned browser that loses one of its profiles is disconnected.
  const allow = async (ids, any) => {
    const lost = any ? [] : running.filter((id) => !ids.includes(id))
    if (lost.length) {
      const names = lost.map((id) => profiles.find((p) => p.id === id)?.name || id).join(', ')
      const ok = await confirm(i18nOr('ui6SetBrowser.access_lost', { browser: title, names }), { defaultCancel: true })
      if (!ok) return false
    }
    await onAllow(ids, any)
    return true
  }

  const choose = async (next) => {
    if (next !== 'specific') {
      if (await allow([], next === 'any')) setPicking(false)
      return
    }
    setPicking(true)
    // Coming from "any", start from the profiles it already runs.
    const ids = running.filter((id) => profiles.some((p) => p.id === id))
    if (stored === 'any' && ids.length) await allow(ids, false)
  }

  const toggle = (id) => {
    setPicking(true)
    // While "any" is still stored, nothing is ticked and the first tick sets the limit.
    const now = stored === 'any' ? [] : allowed
    return allow(now.includes(id) ? now.filter((x) => x !== id) : [...now, id], false)
  }

  const revoke = async () => {
    if (await confirm(i18nOr('ui6SetBrowser.revoke_confirm', { browser: title }), { defaultCancel: true })) await onRevoke()
  }

  const status = stored === 'any'
    ? i18nOr('ui6SetBrowser.access_status_any')
    : stored === 'none'
      ? i18nOr('ui6SetBrowser.access_status_none')
      : i18nOr('ui6SetBrowser.access_status', { count: allowed.length })
  return (
    <div data-paired={access.paired_id} style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
      <div style={line}>
        <div style={{ ...hint, flex: 1, minWidth: 160 }}>
          <span data-testid="access-status">{status}</span>
          {' · '}{i18nOr('ui6SetBrowser.paired_as', { label: pairedLabel || i18nOr('ui6SetBrowser.browser'), id: access.paired_id.slice(0, 8) })}
        </div>
        <select
          aria-label={i18nOr('ui6SetBrowser.access_for', { browser: title })}
          value={mode}
          disabled={disabled}
          onChange={(e) => choose(e.target.value)}
          style={{ minWidth: 180 }}
        >
          <option value="specific">{i18nOr('ui6SetBrowser.access_specific')}</option>
          <option value="any">{i18nOr('ui6SetBrowser.access_any')}</option>
          <option value="none">{i18nOr('ui6SetBrowser.access_none')}</option>
        </select>
        <button
          type="button" className="btn btn-sm btn-danger" disabled={disabled} onClick={revoke}
          aria-label={i18nOr('ui6SetBrowser.revoke_for', { browser: title })}
        >
          {i18nOr('ui6SetBrowser.revoke')}
        </button>
      </div>
      {mode === 'specific' && (
        <div role="group" aria-label={i18nOr('ui6SetBrowser.access_profiles', { browser: title })} style={line}>
          {profiles.map((p) => (
            <label key={p.id} style={check}>
              <input
                type="checkbox" disabled={disabled}
                checked={stored !== 'any' && allowed.includes(p.id)}
                onChange={() => toggle(p.id)}
              />
              {p.name}
            </label>
          ))}
        </div>
      )}
    </div>
  )
}
