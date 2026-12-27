import { useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { openStartApi } from '../../lib/openStartApi.js'
import { MAX_TEXT, ASK_ACCESS, LIMIT_KEYS, LIMIT_PRESETS, EVERYTHING_LINES, LINES, JUDGING_POLICIES, PER_ASK_CHOICES, buildCharter, emptyForm, modelChoices, catalogChoices, defaultPins, textProblem } from '../../lib/openCharter.js'
import { OpenStartReview } from './OpenStartReview.jsx'
import { unboundText } from './useRunUnbound.js'
import './OpenStartForm.css'

// The entry warning and the simplified start form of the open-ended chat mode. The CLI decides what can start (the
// probe), what the charter means (render) and whether the derived phrase is right (start); this shows a concise warning
// alert with an OK button, then a clean form (goal, optional checks, budget, Review) with everything else tucked inside
// collapsible Advanced options pre-filled with smart defaults, and hands the one approval to the CLI.

const ADVANCED_ERROR_KEYS = ['limits', 'lines', 'boss', 'verifier', 'judging', 'perAsk']

const normalizeSuggested = list => (Array.isArray(list) ? list : []).map(c => {
  if (typeof c === 'string') return { kind: 'rubric', text: c }
  if (c?.kind === 'command') return { kind: 'command', command: String(c.command || ''), expected: String(c.expected || '') }
  return { kind: 'rubric', text: String(c?.text || '') }
}).filter(c => (c.kind === 'command' ? c.command.trim() && c.expected.trim() : c.text.trim()))

// errorId is the id of the message that explains why the field is refused; it links it to the field.
function Text({ id, label, value, onChange, area, mono, errorId, className = '', ...rest }) {
  const Tag = area ? 'textarea' : 'input'
  const inputClass = `${area ? 'osf-textarea' : 'osf-input'}${mono ? ' osf-mono' : ''}`
  return (
    <label className={`osf-field${className ? ` ${className}` : ''}`}>
      <span className="osf-field-label">{label}</span>
      <Tag id={id} aria-label={label} value={value} onChange={e => onChange(e.target.value)} className={inputClass}
        aria-describedby={errorId} aria-invalid={errorId ? 'true' : undefined} {...rest} />
    </label>
  )
}

const Err = ({ id, children }) => (children ? <span id={id} role="alert" className="osf-error">{children}</span> : null)

// A list of values. A value that is not in the list (a form from before, a model no longer in the roster) is still shown, so it is never hidden.
function Pick({ label, value, options, onChange, errorId, t }) {
  const shown = value && !options.includes(value) ? [value, ...options] : options
  return (
    <label className="osf-field">
      <span className="osf-field-label">{label}</span>
      <select aria-label={label} value={value} onChange={e => onChange(e.target.value)} className="osf-select"
        aria-describedby={errorId} aria-invalid={errorId ? 'true' : undefined}>
        {!value && <option value="">{t('openStart.choose')}</option>}
        {shown.map(o => <option key={o} value={o}>{o}</option>)}
      </select>
    </label>
  )
}

const uniq = list => [...new Set(list)]

// With a roster the pin is three linked lists: the provider, then the models of that provider, then its versions. Without
// one (no model validated yet, or it could not be read) the three are typed as before.
function PinFields({ t, who, pin, onChange, errorId, choices }) {
  const names = { provider: 'Provider', model: 'Model', version: 'Version' }
  const label = k => t(`openStart.${who}${names[k]}`)
  if (!choices.length) {
    return (
      <div className="osf-pin-row">
        {Object.keys(names).map(k => <Text key={k} label={label(k)} value={pin[k]} mono errorId={errorId} onChange={v => onChange({ ...pin, [k]: v })} />)}
      </div>
    )
  }
  const ofProvider = choices.filter(c => c.provider === pin.provider)
  const ofModel = ofProvider.filter(c => c.model === pin.model)
  const choose = c => onChange({ provider: c.provider, model: c.model, version: c.version })
  return (
    <div className="osf-pin-row">
      <Pick t={t} label={label('provider')} value={pin.provider} errorId={errorId} options={uniq(choices.map(c => c.provider))}
        onChange={v => choose(choices.find(c => c.provider === v))} />
      <Pick t={t} label={label('model')} value={pin.model} errorId={errorId} options={uniq(ofProvider.map(c => c.model))}
        onChange={v => choose(ofProvider.find(c => c.model === v))} />
      <Pick t={t} label={label('version')} value={pin.version} errorId={errorId} options={uniq(ofModel.map(c => c.version))}
        onChange={v => onChange({ ...pin, version: v })} />
    </div>
  )
}

export function OpenStartForm({ getChat = null, onChat, onStarted }) {
  const { t } = useTranslation()
  const [entry, setEntry] = useState(null)
  const [acked, setAcked] = useState(false)
  const [advancedOpen, setAdvancedOpen] = useState(false)
  const [form, setForm] = useState(emptyForm)
  const [errors, setErrors] = useState({})
  const [review, setReview] = useState(null) // { charter, preview } once the CLI has rendered it
  const [reviewError, setReviewError] = useState('')
  const [suggesting, setSuggesting] = useState(false)
  const [suggested, setSuggested] = useState(null) // { criteria, source } when AI suggested checks for empty criteria
  const [busy, setBusy] = useState(false)
  const [done, setDone] = useState(false) // started: nothing can be submitted again
  const [mayExist, setMayExist] = useState(false) // a start ended unknown: a run may exist
  const [choices, setChoices] = useState([]) // the models the pins can name, from the validated roster; empty: type the pins

  useEffect(() => {
    let live = true
    openStartApi.entry().then(r => { if (live) setEntry(r) }).catch(e => { if (live) setEntry({ error: String(e?.message || e) }) })
    // The models only fill the lists and the first pins: any failure leaves the typed fields.
    const apply = found => {
      if (!live || !found.length) return false
      setChoices(found)
      // Pins the person has not touched start as a boss and a different verifier; the form never overwrites what they chose.
      setForm(f => (f.pins.boss.provider || f.pins.verifier.provider ? f : { ...f, pins: { ...f.pins, ...defaultPins(found) } }))
      return true
    }
    // The validated roster first; a machine with none falls back to the installed runtimes' own model lists.
    Promise.resolve().then(() => openStartApi.roster?.()).then(r => modelChoices(r)).catch(() => [])
      .then(found => apply(found) || Promise.resolve().then(() => openStartApi.catalog?.()).then(c => apply(catalogChoices(c))))
      .catch(() => {})
    return () => { live = false }
  }, [])

  const set = patch => {
    setForm(f => ({ ...f, ...patch }))
    setReview(null)
    if ('goal' in patch || 'criteria' in patch) setSuggested(null)
  }
  const criteria = form.criteria
  const setCriterion = (i, patch) => set({ criteria: criteria.map((c, j) => (j === i ? { ...c, ...patch } : c)) })
  const toggleLine = l => set({ lines: form.lines.includes(l) ? form.lines.filter(x => x !== l) : [...form.lines, l] })
  const preset = name => set({ limitsPreset: name, limits: { ...LIMIT_PRESETS[name] } })
  const perAsk = (patch) => set({ perAsk: { ...form.perAsk, ...patch } })
  const err = useMemo(() => Object.fromEntries(Object.entries(errors).map(([k]) => [k, t(`openStart.err.${k}`)])), [errors, t])

  const renderCharter = async targetForm => {
    const { charter, errors: found } = buildCharter(targetForm)
    setErrors(found); setReviewError(''); setReview(null)
    if (!charter) {
      const pinTexts = [targetForm.pins.judging, ...[targetForm.pins.boss, targetForm.pins.verifier].flatMap(p => [p.provider, p.model, p.version])]
      if (ADVANCED_ERROR_KEYS.some(k => found[k]) || (found.text && pinTexts.some(textProblem))) setAdvancedOpen(true)
      return
    }
    setBusy(true)
    try {
      const preview = await openStartApi.render(charter, getChat?.())
      if (preview?.error || !preview?.hash) setReviewError(String(preview?.error || preview?.detail || t('openStart.previewFailed')))
      else setReview({ charter, preview })
    } catch (e) {
      setReviewError(String(e?.message || e))
    } finally {
      setBusy(false)
    }
  }

  const doReview = async () => {
    const { charter, errors: found } = buildCharter(form)
    setErrors(found); setReviewError(''); setReview(null)
    if (!charter) {
      const pinTexts = [form.pins.judging, ...[form.pins.boss, form.pins.verifier].flatMap(p => [p.provider, p.model, p.version])]
      if (ADVANCED_ERROR_KEYS.some(k => found[k]) || (found.text && pinTexts.some(textProblem))) setAdvancedOpen(true)
      return
    }
    if (form.criteria.length === 0 && typeof openStartApi.suggestCriteria === 'function') {
      setSuggested(null)
      setSuggesting(true)
      try {
        const res = await openStartApi.suggestCriteria?.(form.goal.trim(), form.pins.boss)
        if (res?.error) {
          setReviewError(String(res.error || res.detail || t('openStart.suggestFailed')))
          return
        }
        const items = normalizeSuggested(res?.criteria)
        if (!items.length) {
          setReviewError(t('openStart.suggestFailed'))
          return
        }
        setSuggested({ criteria: items, source: String(res?.source || '') })
      } catch (e) {
        setReviewError(String(e?.message || e))
      } finally {
        setSuggesting(false)
      }
      return
    }
    await renderCharter(form)
  }

  const updateSuggested = (i, patch) => {
    setSuggested(prev => (prev ? { ...prev, criteria: prev.criteria.map((c, j) => (j === i ? { ...c, ...patch } : c)) } : prev))
  }

  const canAcceptSuggested = !!suggested?.criteria?.length && suggested.criteria.every(c => (
    c.kind === 'command' ? Boolean(c.command?.trim() && c.expected?.trim()) : Boolean(c.text?.trim())
  ))

  const acceptSuggested = async () => {
    if (!suggested) return
    const nextForm = { ...form, criteria: suggested.criteria }
    const { charter, errors: found } = buildCharter(nextForm)
    if (!charter) {
      setErrors(found)
      return
    }
    setForm(nextForm)
    setSuggested(null)
    await renderCharter(nextForm)
  }

  const dismissSuggested = () => setSuggested(null)

  const goalLen = [...form.goal].length

  if (!entry) return <div role="status" className="osf-loading">{t('openStart.loading')}</div>
  return (
    <div data-testid="open-start" className="osf-root">
      {entry.mode_available && entry.warning && (
        <p role="alert" data-testid="open-unbound-warning" className="osf-banner-danger">
          {unboundText(t, entry.warning)}
        </p>
      )}
      {!entry.mode_available ? (
        <p role="alert" data-testid="open-unavailable" className="osf-unavailable">
          {t('openStart.unavailable', { reason: entry.reason || entry.error || entry.detail || t('openStart.unknownReason') })}
        </p>
      ) : !acked ? (
        <section role="alertdialog" data-testid="open-warning-alert" aria-label={t('openStart.entryTitle')} className="osf-warning-card">
          <div className="osf-warning-header">
            <svg className="osf-warning-icon" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <path d="M10.29 3.86L1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0z" />
              <line x1="12" y1="9" x2="12" y2="13" />
              <line x1="12" y1="17" x2="12.01" y2="17" />
            </svg>
            <strong className="osf-warning-title">{t('openStart.entryTitle')}</strong>
          </div>
          <p className="osf-warning-body">{t('openStart.warningBody')}</p>
          <div className="osf-warning-actions">
            <button type="button" className="btn btn-primary" onClick={() => setAcked(true)}>{t('openStart.warningOk')}</button>
          </div>
        </section>
      ) : (
        <fieldset disabled={done} className="osf-fieldset-root">
          <section className="osf-card">
            <Text label={t('openStart.goal')} placeholder={t('openStart.goalPlaceholder')} value={form.goal} onChange={v => set({ goal: v })} area rows={4} errorId={err.goal ? 'open-err-goal' : undefined} />
            <div className="osf-goal-meta">
              <span data-testid="open-goal-count" className={`osf-counter${goalLen > MAX_TEXT ? ' is-over' : ''}`}>{goalLen}/{MAX_TEXT}</span>
            </div>
            <Err id="open-err-goal">{err.goal}</Err>
            <Err id="open-err-text">{err.text}</Err>

            <div className="osf-divider">
              <span className="osf-section-title">{t('openStart.criteriaTitle')}</span>
              <p className="osf-hint">{t('openStart.criteriaHint')}</p>
              {criteria.map((c, i) => (
                <div key={i} className="osf-criterion-row">
                  {c.kind === 'command' ? (
                    <>
                      <Text label={t('openStart.criterionCommand', { n: i + 1 })} placeholder={t('openStart.criterionCommandPlaceholder')} value={c.command || ''} mono onChange={v => setCriterion(i, { command: v })} />
                      <Text label={t('openStart.criterionExpected', { n: i + 1 })} placeholder={t('openStart.criterionExpectedPlaceholder')} value={c.expected || ''} mono onChange={v => setCriterion(i, { expected: v })} />
                    </>
                  ) : (
                    <Text label={t('openStart.criterionRubric', { n: i + 1 })} placeholder={t('openStart.criterionRubricPlaceholder')} value={c.text || ''} onChange={v => setCriterion(i, { text: v })} />
                  )}
                  <button type="button" className="btn btn-ghost btn-sm osf-remove-btn" aria-label={t('openStart.removeN', { n: i + 1 })} onClick={() => set({ criteria: criteria.filter((_, j) => j !== i) })}>{t('openStart.remove')}</button>
                </div>
              ))}
              <div className="osf-actions-row">
                <button type="button" className="btn btn-secondary btn-sm" onClick={() => set({ criteria: [...criteria, { kind: 'command', command: '', expected: '' }] })}>{t('openStart.addCommand')}</button>
                <button type="button" className="btn btn-secondary btn-sm" onClick={() => set({ criteria: [...criteria, { kind: 'rubric', text: '' }] })}>{t('openStart.addRubric')}</button>
              </div>
              <Err id="open-err-criteria">{err.criteria}</Err>
            </div>
          </section>

          <fieldset className="osf-card" aria-describedby={err.budget ? 'open-err-budget' : undefined}>
            <legend className="osf-card-legend">{t('openStart.budget')}</legend>
            <div className="osf-radio-group">
              <label className={`osf-radio-card${form.budget.choice === 'unlimited' ? ' is-selected' : ''}`}>
                <input type="radio" name="open-budget" checked={form.budget.choice === 'unlimited'} onChange={() => set({ budget: { choice: 'unlimited', usd: '' } })} />
                <span>{t('openStart.budgetUnlimited')}</span>
              </label>
              <label className={`osf-radio-card${form.budget.choice === 'fixed' ? ' is-selected' : ''}`}>
                <input type="radio" name="open-budget" checked={form.budget.choice === 'fixed'} onChange={() => set({ budget: { ...form.budget, choice: 'fixed' } })} />
                <span>{t('openStart.budgetFixed')}</span>
              </label>
            </div>
            {form.budget.choice === 'fixed' && (
              <Text className="osf-budget-usd" label={t('openStart.budgetUsd')} value={form.budget.usd} mono onChange={v => set({ budget: { choice: 'fixed', usd: v } })} inputMode="decimal" />
            )}
            <Err id="open-err-budget">{err.budget}</Err>
          </fieldset>

          {mayExist && <p role="alert" data-testid="open-may-exist" className="osf-banner-danger">{t('openStart.mayExist')}</p>}

          <div className="osf-submit-bar">
            <button type="button" className="btn btn-ghost btn-sm osf-advanced-toggle" data-testid="open-advanced-toggle" aria-expanded={advancedOpen} aria-controls="open-advanced-panel" onClick={() => setAdvancedOpen(v => !v)}>
              <span className="osf-chevron" aria-hidden="true">{advancedOpen ? '▾' : '▸'}</span>
              {t('openStart.advancedOptions')}
            </button>
            <button type="button" className="btn btn-primary osf-review-btn" disabled={busy || suggesting || done} aria-busy={busy || suggesting ? 'true' : 'false'} onClick={doReview}>{t('openStart.review')}</button>
          </div>
          {suggesting && <p role="status" data-testid="open-suggesting" className="osf-status-info">{t('openStart.suggesting')}</p>}
          {reviewError && <p role="alert" className="osf-error">{reviewError}</p>}

          {suggested && (
            <section role="region" aria-label={t('openStart.suggestTitle')} data-testid="open-suggest-criteria" className="osf-card osf-suggest-card">
              <div className="osf-suggest-header">
                <span className="osf-section-title osf-suggest-title">{t('openStart.suggestTitle')}</span>
                <p className="osf-hint">{t('openStart.suggestHint')}</p>
              </div>
              <div className="osf-suggest-list">
                {suggested.criteria.map((c, i) => (
                  <div key={i} className="osf-suggest-item">
                    {c.kind === 'command' ? (
                      <>
                        <Text label={t('openStart.criterionCommand', { n: i + 1 })} value={c.command || ''} mono onChange={v => updateSuggested(i, { command: v })} />
                        <Text label={t('openStart.criterionExpected', { n: i + 1 })} value={c.expected || ''} mono onChange={v => updateSuggested(i, { expected: v })} />
                      </>
                    ) : (
                      <Text label={t('openStart.suggestCriterionLabel', { n: i + 1 })} value={c.text || ''} area rows={2} onChange={v => updateSuggested(i, { text: v })} />
                    )}
                  </div>
                ))}
              </div>
              <div className="osf-suggest-actions">
                <button type="button" className="btn btn-ghost btn-sm" data-testid="open-suggest-dismiss" disabled={busy} onClick={dismissSuggested}>{t('openStart.suggestDismiss')}</button>
                <button type="button" className="btn btn-primary" data-testid="open-suggest-accept" disabled={busy || done || !canAcceptSuggested} onClick={acceptSuggested}>{t('openStart.suggestAccept')}</button>
              </div>
            </section>
          )}

          {advancedOpen && (
            <div id="open-advanced-panel" data-testid="open-advanced-panel" className="osf-advanced-panel">
              <fieldset className="osf-card">
                <legend className="osf-card-legend">{t('openStart.linesTitle')}</legend>
                <div className="osf-actions-row">
                  <button type="button" className="btn btn-secondary btn-sm" onClick={() => set({ lines: [...EVERYTHING_LINES] })}>{t('openStart.linesEverything')}</button>
                  <button type="button" className="btn btn-secondary btn-sm" onClick={() => set({ lines: [] })}>{t('openStart.linesNone')}</button>
                </div>
                <div className="osf-checkbox-list">
                  {LINES.map(l => (
                    <label key={l} data-testid={`open-line-${l}`} className="osf-checkbox-row">
                      <input type="checkbox" aria-label={t(`openStart.line.${l}`)} checked={form.lines.includes(l)} onChange={() => toggleLine(l)} />
                      <span>
                        {t(`openStart.line.${l}`)}
                        {l === 'platform_caps' && <em> {t('openStart.byNameOnly')}</em>}
                      </span>
                    </label>
                  ))}
                </div>
              </fieldset>

              <section className="osf-card">
                <span className="osf-section-title">{t('openStart.limits')}</span>
                <div className="osf-actions-row">
                  {Object.keys(LIMIT_PRESETS).map(name => (
                    <button key={name} type="button" className="btn btn-secondary btn-sm osf-preset-btn" aria-pressed={form.limitsPreset === name} onClick={() => preset(name)}>{t(`openStart.preset.${name}`)}</button>
                  ))}
                </div>
                <div className="osf-grid">
                  {LIMIT_KEYS.map(k => (
                    <Text key={k} label={t(`openStart.limit.${k}`)} mono errorId={err.limits ? 'open-err-limits' : undefined} value={String(form.limits[k])} onChange={v => set({ limitsPreset: 'custom', limits: { ...form.limits, [k]: v } })} />
                  ))}
                </div>
                <Err id="open-err-limits">{err.limits}</Err>
              </section>

              <section className="osf-card">
                <span className="osf-section-title">{t('openStart.pins')}</span>
                <PinFields t={t} who="boss" choices={choices} pin={form.pins.boss} errorId={err.boss ? 'open-err-boss' : undefined} onChange={p => set({ pins: { ...form.pins, boss: p } })} />
                <Err id="open-err-boss">{err.boss}</Err>
                <PinFields t={t} who="verifier" choices={choices} pin={form.pins.verifier} errorId={err.verifier ? 'open-err-verifier' : undefined} onChange={p => set({ pins: { ...form.pins, verifier: p } })} />
                <Err id="open-err-verifier">{err.verifier}</Err>
                <Pick t={t} label={t('openStart.judging')} value={form.pins.judging} options={JUDGING_POLICIES} errorId={err.judging ? 'open-err-judging' : undefined} onChange={v => set({ pins: { ...form.pins, judging: v } })} />
                <Err id="open-err-judging">{err.judging}</Err>
              </section>

              <section className="osf-card">
                <label className="osf-checkbox-row">
                  <input type="checkbox" checked={form.perAsk.enabled} onChange={e => perAsk({ enabled: e.target.checked })} />
                  <span>{t('openStart.perAskOn')}</span>
                </label>
                {!form.perAsk.enabled && <p className="osf-hint">{t('openStart.perAskDeny')}</p>}
                {form.perAsk.enabled && (
                  <div className="osf-grid" aria-describedby={err.perAsk ? 'open-err-perask' : undefined}>
                    <Pick t={t} label={t('openStart.askSpend')} value={form.perAsk.spendUsd} options={PER_ASK_CHOICES.spendUsd} onChange={v => perAsk({ spendUsd: v })} />
                    <Pick t={t} label={t('openStart.askTasks')} value={form.perAsk.tasks} options={PER_ASK_CHOICES.tasks} onChange={v => perAsk({ tasks: v })} />
                    <Pick t={t} label={t('openStart.askDepth')} value={form.perAsk.depth} options={PER_ASK_CHOICES.depth} onChange={v => perAsk({ depth: v })} />
                    <Pick t={t} label={t('openStart.askRunSpend')} value={form.perAsk.runSpendUsd} options={PER_ASK_CHOICES.runSpendUsd} onChange={v => perAsk({ runSpendUsd: v })} />
                    <Pick t={t} label={t('openStart.askRunTasks')} value={form.perAsk.runTasks} options={PER_ASK_CHOICES.runTasks} onChange={v => perAsk({ runTasks: v })} />
                    <label className="osf-field">
                      <span className="osf-field-label">{t('openStart.askAccess')}</span>
                      <select aria-label={t('openStart.askAccess')} value={form.perAsk.access} onChange={e => perAsk({ access: e.target.value })} className="osf-select">
                        {ASK_ACCESS.map(a => <option key={a} value={a}>{a}</option>)}
                      </select>
                    </label>
                  </div>
                )}
                <Err id="open-err-perask">{err.perAsk}</Err>
              </section>

              {entry.not_defended && (
                <section className="osf-card">
                  <span data-testid="open-platform" className="osf-section-title">{t('openStart.platform', { platform: entry.platform || '' })}</span>
                  <pre data-testid="open-not-defended" className="osf-pre">{entry.not_defended}</pre>
                </section>
              )}
            </div>
          )}

          {review && <OpenStartReview key={review.preview.start_token} charter={review.charter} preview={review.preview} getChat={getChat} onChat={onChat} onStarted={r => { setDone(true); onStarted?.(r) }} onUnknown={() => setMayExist(true)} />}
        </fieldset>
      )}
    </div>
  )
}
