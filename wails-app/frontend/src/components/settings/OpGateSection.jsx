import { useState, useEffect, useCallback, useRef } from 'react'
import { useTranslation } from 'react-i18next'
import { api } from '../../services/api.js'

// Per-name operator gates (`monoagentcli config opgate list|enable|disable <name>`).
// All gates are ON (guarded) by default. Only the human operator can toggle a gate;
// agents can never disable a gate themselves.

const mono = 'var(--font-mono)'
const card = {
  background: 'var(--surface)', border: '1px solid var(--border)', borderRadius: 'var(--radius-lg)',
  padding: '16px 20px', display: 'flex', flexDirection: 'column', gap: 12, marginBottom: 28,
}
const hint = { fontFamily: 'var(--font-body)', fontSize: 10.5, color: 'var(--text-muted)', lineHeight: 1.5 }
const warnBox = {
  background: 'rgba(234, 179, 8, 0.10)', border: '1px solid rgba(234, 179, 8, 0.40)',
  borderRadius: 'var(--radius-md)', padding: '10px 12px',
  fontFamily: 'var(--font-body)', fontSize: 11, color: 'var(--yellow)', lineHeight: 1.5,
}
const grid = {
  display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(280px, 1fr))', gap: 8,
}
const row = (enabled) => ({
  display: 'flex', alignItems: 'flex-start', gap: 10, padding: '8px 10px',
  borderRadius: 'var(--radius-md)',
  border: `1px solid ${enabled ? 'var(--border)' : 'rgba(234, 179, 8, 0.45)'}`,
  background: enabled ? 'transparent' : 'rgba(234, 179, 8, 0.06)',
  cursor: 'pointer',
})

export default function OpGateSection() {
  const { t } = useTranslation()
  const [data, setData] = useState(null)
  const [loading, setLoading] = useState(true)
  const [busyGate, setBusyGate] = useState('')
  const [err, setErr] = useState('')
  const seqRef = useRef(0)

  const load = useCallback(async () => {
    const seq = ++seqRef.current
    setLoading(true)
    setErr('')
    try {
      const res = await api.opGateList()
      if (seq !== seqRef.current) return
      setData(res)
      setErr('')
    } catch (e) {
      if (seq === seqRef.current) setErr(String(e?.message || e))
    } finally {
      if (seq === seqRef.current) setLoading(false)
    }
  }, [])
  useEffect(() => {
    load()
    return () => { ++seqRef.current }
  }, [load])

  const toggle = async (name, enabled) => {
    const seq = ++seqRef.current
    setBusyGate(name)
    setErr('')
    try {
      const res = await api.opGateSet(name, enabled)
      if (seq === seqRef.current) setData(res)
    } catch (e) {
      if (seq === seqRef.current) setErr(t('settings.opGate.saveError', { message: String(e?.message || e) }))
    } finally {
      if (seq === seqRef.current) setBusyGate('')
    }
  }

  const gates = data?.gates || []
  const disabled = data?.disabled || []

  return (
    <div data-testid="opgate-section" style={card}>
      <div style={hint}>{t('settings.opGate.hint')}</div>

      {disabled.length > 0 && (
        <div role="alert" data-testid="opgate-disabled-warning" style={warnBox}>
          <strong>{t('settings.opGate.warningTitle')}</strong>{' '}
          {t('settings.opGate.warningBody', { count: disabled.length, gates: disabled.join(', ') })}
        </div>
      )}

      {loading && !data && (
        <div role="status" style={hint}>{t('settings.opGate.loading')}</div>
      )}

      {gates.length > 0 && (
        <div style={grid}>
          {gates.map((g) => (
            <label key={g.name} style={row(g.enabled)} data-testid={`opgate-row-${g.name}`}>
              <input
                type="checkbox"
                checked={!!g.enabled}
                disabled={busyGate === g.name}
                onChange={(e) => toggle(g.name, e.target.checked)}
                aria-label={g.name}
                style={{ marginTop: 2, accentColor: '#00b4d8' }}
              />
              <span style={{ display: 'flex', flexDirection: 'column', gap: 2, minWidth: 0 }}>
                <span style={{ fontFamily: mono, fontSize: 11.5, color: g.enabled ? 'var(--text-primary)' : 'var(--yellow)', fontWeight: 600 }}>
                  {g.name}
                </span>
                <span style={{ ...hint, fontSize: 10 }}>{g.description}</span>
              </span>
            </label>
          ))}
        </div>
      )}

      {err && (
        <div role="alert" data-testid="opgate-error" style={{ ...hint, color: 'var(--red)', wordBreak: 'break-word', display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 10 }}>
          <span>{err}</span>
          {!data && <button type="button" className="btn btn-secondary btn-sm" onClick={load}>{t('settings.opGate.retry')}</button>}
        </div>
      )}
    </div>
  )
}
