import { useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { BellRing, ExternalLink, Send, Check, X, Briefcase } from 'lucide-react'
import ReactMarkdown from 'react-markdown'
import remarkGfm from 'remark-gfm'
import { api } from '../../services/api.js'
import { itemsForConversation } from '../../lib/personItems.js'
import { usePersonItemsContext } from './PersonItemsContext.jsx'
import { MuteToggle } from './PersonItemCard.jsx'
import { PersonCard } from './AskItemCard.jsx'
import { PursuitWaitCard } from './PursuitWaitCard.jsx'
import { SafeMarkdownImage } from '../chat/ChatMarkdown.jsx'
import { confirm } from '../ConfirmDialog.jsx'
import { parseHilMessage, formatHilAnswers, isLikelyTruncatedHilMessage } from './hilFormParser.js'
import './personitem.css'

const hilMdComponents = {
  h1: (p) => <h1 style={{ fontSize: 14, margin: '0.4em 0 0.25em', color: 'var(--text-primary)' }} {...p} />,
  h2: (p) => <h2 style={{ fontSize: 13, margin: '0.4em 0 0.25em', color: 'var(--text-primary)' }} {...p} />,
  h3: (p) => <h3 style={{ fontSize: 12, margin: '0.35em 0 0.2em', color: 'var(--text-primary)' }} {...p} />,
  p: (p) => <p style={{ margin: '0.35em 0', lineHeight: 1.5 }} {...p} />,
  strong: (p) => <strong style={{ color: 'var(--text-primary)' }} {...p} />,
  a: (p) => <a style={{ color: 'var(--cyan, #00b4d8)' }} target="_blank" rel="noreferrer" {...p} />,
  img: SafeMarkdownImage,
  ul: (p) => <ul style={{ margin: '0.3em 0', paddingLeft: 18 }} {...p} />,
  ol: (p) => <ol style={{ margin: '0.3em 0', paddingLeft: 18 }} {...p} />,
  li: (p) => <li style={{ margin: '0.18em 0' }} {...p} />,
  code: (p) => <code style={{ background: 'rgba(255,255,255,0.06)', padding: '1px 4px', borderRadius: 4, fontFamily: 'var(--font-mono)', fontSize: '0.92em' }} {...p} />,
  pre: (p) => <pre style={{ background: 'rgba(0,0,0,0.35)', border: '1px solid var(--border)', borderRadius: 6, padding: 8, overflow: 'auto', fontSize: 11 }} {...p} />,
  table: (p) => <table style={{ width: '100%', borderCollapse: 'collapse', margin: '0.45em 0', fontSize: 11 }} {...p} />,
  th: (p) => <th style={{ border: '1px solid var(--border)', padding: '4px 7px', textAlign: 'left', background: 'rgba(255,255,255,0.05)', color: 'var(--text-primary)' }} {...p} />,
  td: (p) => <td style={{ border: '1px solid var(--border)', padding: '4px 7px', verticalAlign: 'top' }} {...p} />,
}

// A card item: a giant plan waiting for approval, or a critical ask of a lead (it names its ask).
const isPlan = it => (it?.kind === 'plan_approval' && it.sessionId > 0) || (it?.kind === 'ancestor_question' && it.askId > 0)

// useKeepFocus: an answered card leaves the page and takes the focus held in it along (to the body). Wrapping
// answer arms it; once the list changes and the focus is nowhere, fallback() names where it goes (a composer, the
// tray button); a refused answer keeps the card, so nothing is armed.
function useKeepFocus(count, fallback) {
  const armed = useRef(false)
  const fb = useRef(fallback)
  fb.current = fallback
  useEffect(() => {
    if (!armed.current) return
    armed.current = false
    const a = document.activeElement
    if (!a || a === document.body) fb.current()?.focus?.()
  }, [count])
  return answer => async (verb, ...rest) => {
    armed.current = verb !== 'ask'
    const res = await answer(verb, ...rest)
    if (res?.error) armed.current = false
    return res
  }
}
const composer = () => document.querySelector('[data-testid="bubble-overlay"] textarea:not([disabled])') || document.querySelector('[data-testid="bubble-overlay"]')

// PersonItemsRegion is the answer cards in one agent's pane (root or lite): the plan items of the
// session this chat is the agent of, above the transcript so they are seen at once.
export function PersonItemsRegion({ conversationId }) {
  const { t } = useTranslation()
  const { items, answer, review, expand } = usePersonItemsContext()
  const mine = itemsForConversation(items, conversationId).filter(isPlan)
  const keep = useKeepFocus(mine.length, composer)
  if (mine.length === 0) return null
  return (
    <div className="pi-region" data-testid="person-items-pane" role="region" aria-label={t('personItem.regionLabel')} aria-live="polite">
      {mine.map(it => <PersonCard key={it.id} item={it} onAnswer={keep(answer)} onReview={it => review(it.id)} onExpand={expand} />)}
    </div>
  )
}

// PersonItemTray is the dock's way to the same cards: an amber button with the count that opens
// them, so a plan is answerable without finding the agent first. It pulses until it is opened.
export function PersonItemTray() {
  const { t } = useTranslation()
  const { items, answer, review, expand, openAgent } = usePersonItemsContext()
  const list = items.filter(isPlan)
  const [open, setOpen] = useState(false)
  const [seenCount, setSeenCount] = useState(0)
  const root = useRef(null)
  const btn = useRef(null)
  const keep = useKeepFocus(list.length, () => btn.current || composer())
  useEffect(() => {
    if (!open) return undefined
    const onDoc = e => { if (root.current && !root.current.contains(e.target)) setOpen(false) }
    document.addEventListener('mousedown', onDoc)
    return () => document.removeEventListener('mousedown', onDoc)
  }, [open])
  useEffect(() => { if (list.length === 0) setOpen(false) }, [list.length])
  if (list.length === 0) return null
  const fresh = !open && list.length > seenCount
  return (
    <div className="pi-tray" ref={root} data-testid="person-tray"
      onKeyDown={e => { if (e.key === 'Escape' && open) { e.stopPropagation(); setOpen(false); btn.current?.focus() } }}>
      <button type="button" ref={btn} className="pi-tray-btn" data-fresh={fresh} aria-expanded={open} aria-haspopup="true"
        aria-label={t('personItem.trayLabel', { count: list.length })} title={t('personItem.trayLabel', { count: list.length })}
        onClick={() => { setOpen(o => !o); setSeenCount(list.length) }}>
        <BellRing size={16} aria-hidden="true" />
        <span className="pi-tray-count" aria-hidden="true">{list.length > 9 ? '9+' : list.length}</span>
      </button>
      {open && (
        <div className="pi-tray-pop" role="region" aria-label={t('personItem.regionLabel')}>
          {list.map(it => <PersonCard key={it.id} item={it} onAnswer={keep(answer)} onReview={it => review(it.id)} onExpand={expand} onOpenAgent={openAgent} />)}
        </div>
      )}
    </div>
  )
}

// PersonItemsInbox is the section at the top of the inbox (the Human in Loop panel): every open
// item, a plan as its full card, a pursuit that waits for the person as its card (#1833), any other kind as a row that opens the
// chat it was raised in.
// PausedAgentCard shows a boss_paused or stalled_mission item with the agent's latest
// message (so the user immediately sees what decision is needed), quick action buttons
// (Approve all, Reject all, Dismiss, Open Applications), and an inline reply box to
// steer/resume the boss without hunting through the chat overlay.
function PausedAgentCard({ item, onOpenAgent, onNavigate, onReplied, onDismiss }) {
  const { t } = useTranslation()
  const [reply, setReply] = useState('')
  const [answers, setAnswers] = useState({})
  const [fullMessage, setFullMessage] = useState('')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [sent, setSent] = useState(false)
  const canReply = item.kind === 'boss_paused' && !!item.frontDeskConversationId
  const pendingApprovals = useMemo(() => {
    const raw = item.pendingApprovals || item.pending_approvals
    return Array.isArray(raw) ? raw.filter(Boolean) : []
  }, [item.pendingApprovals, item.pending_approvals])

  // If the CLI's 2000-byte preview truncated the agent's message (cutting off
  // the trailing ```hil-form block), fetch the full latest assistant turn from
  // chat history so the interactive form renders completely.
  useEffect(() => {
    setFullMessage('')
    const preview = item.lastMessage || ''
    const convId = item.conversationId || ''
    if (!convId || !isLikelyTruncatedHilMessage(preview) || typeof api.getChatTurns !== 'function' || typeof api.getChatEvents !== 'function') {
      return undefined
    }
    let cancelled = false
    ;(async () => {
      try {
        const turnsRes = await api.getChatTurns(convId, '', 5)
        const turns = Array.isArray(turnsRes?.items) ? turnsRes.items : []
        for (const turn of turns) {
          if (cancelled || !turn?.id) return
          let afterSeq = 0
          const chunks = []
          for (let pageCount = 0; pageCount < 20; pageCount++) {
            const page = await api.getChatEvents(convId, turn.id, afterSeq, 200)
            if (cancelled) return
            const events = Array.isArray(page?.items) ? page.items : []
            for (const ev of events) {
              if (ev?.type === 'assistant.delta') {
                const payload = typeof ev.payload === 'string'
                  ? (() => { try { return JSON.parse(ev.payload) } catch { return null } })()
                  : ev.payload
                if (payload?.text) chunks.push(payload.text)
              }
            }
            if (events.length === 0 || !page?.hasMore) break
            afterSeq = events[events.length - 1].seq
          }
          const combined = chunks.join('').trim()
          if (combined) {
            if (!cancelled) setFullMessage(combined)
            return
          }
        }
      } catch {
        // Best-effort recovery; fall back to the truncated preview.
      }
    })()
    return () => { cancelled = true }
  }, [item.conversationId, item.lastMessage])

  const effectiveMessage = fullMessage || item.lastMessage || ''
  const hasPendingApprovals = canReply && pendingApprovals.length > 0 && Boolean(effectiveMessage.trim())
  const mentionsApps = /application|apply|cv|cover letter|employer/i.test(effectiveMessage)

  const parsed = useMemo(() => parseHilMessage(effectiveMessage), [effectiveMessage])
  const hasInteractiveQuestions = canReply && parsed.questions.length > 0
  const compiledFormReply = useMemo(
    () => formatHilAnswers(parsed.questions, answers, reply),
    [parsed.questions, answers, reply]
  )

  const setAnswer = (id, value) => {
    setSent(false)
    setAnswers(prev => ({ ...prev, [id]: value }))
  }
  const toggleMulti = (id, opt) => {
    setSent(false)
    setAnswers(prev => {
      const cur = Array.isArray(prev[id]) ? prev[id] : []
      return { ...prev, [id]: cur.includes(opt) ? cur.filter(x => x !== opt) : [...cur, opt] }
    })
  }

  const sendText = async (text, { clearDraft = false } = {}) => {
    const trimmed = String(text || '').trim()
    if (!trimmed || !canReply || busy) return
    setBusy(true); setErr('')
    try {
      await api.steerBoss(item.frontDeskConversationId, trimmed)
      if (clearDraft) {
        setReply('')
        setAnswers({})
      }
      setSent(true)
      onReplied?.()
    } catch (x) {
      setErr(t('personItem.replyError', { message: String(x?.message || x) }))
    } finally {
      setBusy(false)
    }
  }

  const bulkApprovalAction = async (kind) => {
    if (!hasPendingApprovals || busy) return
    const listText = pendingApprovals
      .map(p => `- ${typeof p === 'string' ? p : (p.title || p.label || p.summary || p.id || String(p))}`)
      .join('\n')
    const isApprove = kind === 'approve'
    const ok = await confirm(
      t(isApprove ? 'personItem.approveAllConfirmBody' : 'personItem.rejectAllConfirmBody', { count: pendingApprovals.length, items: listText }),
      {
        title: t(isApprove ? 'personItem.approveAllConfirmTitle' : 'personItem.rejectAllConfirmTitle'),
        confirmLabel: t(isApprove ? 'personItem.approveAll' : 'personItem.rejectAll'),
        danger: !isApprove,
      }
    )
    if (!ok) return
    const baseText = isApprove
      ? 'Operator approved all pending items listed above: proceed with them and update their status in MonoAgent.'
      : 'Operator rejected all pending items listed above: do not submit or execute them. Stop and report final status.'
    const draft = hasInteractiveQuestions ? compiledFormReply : reply.trim()
    const combined = draft ? `${baseText}\n\n${draft}` : baseText
    await sendText(combined, { clearDraft: !!draft })
  }

  const submit = (e) => {
    e?.preventDefault()
    sendText(hasInteractiveQuestions ? compiledFormReply : reply, { clearDraft: true })
  }

  const onTextareaKeyDown = (e) => {
    if (e.key === 'Enter' && (e.ctrlKey || e.metaKey) && !e.nativeEvent?.isComposing) {
      e.preventDefault()
      submit()
    }
  }

  const heading = item.kind === 'boss_paused'
    ? t('personItem.bossPausedTitle')
    : t('personItem.stalledMissionTitle', { id: item.refId || item.sessionId || '' })

  const displayMarkdown = parsed.markdown || (item.kind === 'boss_paused' ? t('personItem.bossPaused') : t('personItem.stalledMission', { id: item.refId }))

  const pillStyle = (active) => ({
    padding: '4px 10px',
    borderRadius: 999,
    fontSize: 11,
    cursor: busy ? 'not-allowed' : 'pointer',
    border: active ? '1px solid var(--cyan, #00b4d8)' : '1px solid var(--border)',
    background: active ? 'rgba(0,180,216,0.18)' : 'rgba(255,255,255,0.03)',
    color: active ? 'var(--cyan, #00b4d8)' : 'var(--text-primary)',
    fontWeight: active ? 600 : 400,
  })

  return (
    <div className="pi-row" data-kind={item.kind} style={{ flexDirection: 'column', alignItems: 'stretch', gap: 10 }}>
      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8, flexWrap: 'wrap' }}>
        <strong style={{ fontSize: 12.5, color: 'var(--text-primary)' }}>{heading}</strong>
        <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
          {onNavigate && mentionsApps && (
            <button type="button" className="btn btn-ghost btn-sm" onClick={() => onNavigate('applications')}>
              <Briefcase size={11} aria-hidden="true" /> {t('personItem.openApplications')}
            </button>
          )}
          {onOpenAgent && (item.conversationId || item.leadConversationId) && (
            <button type="button" className="btn btn-ghost btn-sm" onClick={() => onOpenAgent({ ...item, conversationId: item.conversationId || item.leadConversationId })}>
              <ExternalLink size={11} aria-hidden="true" /> {t('personItem.openAgent')}
            </button>
          )}
        </div>
      </div>

      {parsed.summary && (
        <div style={{
          fontSize: 12, fontWeight: 500, color: 'var(--text-primary)',
          background: 'rgba(0,180,216,0.08)', border: '1px solid rgba(0,180,216,0.28)',
          borderRadius: 6, padding: '8px 10px', lineHeight: 1.45,
        }}>
          {parsed.summary}
        </div>
      )}

      <div className="pi-md" style={{
        fontSize: 11.5, lineHeight: 1.5, color: 'var(--text-secondary)',
        background: 'rgba(255,255,255,0.03)', border: '1px solid var(--border)', borderRadius: 6,
        padding: '8px 12px', maxHeight: 260, overflowY: 'auto',
      }}>
        <ReactMarkdown remarkPlugins={[remarkGfm]} components={hilMdComponents}>
          {displayMarkdown}
        </ReactMarkdown>
      </div>

      {hasInteractiveQuestions && (
        <form onSubmit={submit} data-testid="hil-interactive-form" style={{
          display: 'flex', flexDirection: 'column', gap: 10,
          background: 'rgba(255,255,255,0.025)', border: '1px solid var(--border)',
          borderRadius: 8, padding: '10px 12px',
        }}>
          <div style={{ fontSize: 11, fontWeight: 600, color: 'var(--cyan, #00b4d8)', textTransform: 'uppercase', letterSpacing: '0.04em' }}>
            {t('personItem.quickAnswersHeading')}
          </div>
          {parsed.questions.map((q) => (
            <div key={q.id} style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
              <label htmlFor={`hil-q-${item.id}-${q.id}`} style={{ fontSize: 12, fontWeight: 500, color: 'var(--text-primary)' }}>
                {q.label}
              </label>
              {q.hint && (
                <span style={{ fontSize: 11, color: 'var(--text-muted, #94a3b8)' }}>{q.hint}</span>
              )}
              {q.type === 'boolean' ? (
                <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap', marginTop: 2 }}>
                  {[t('personItem.answerYes'), t('personItem.answerNo')].map((opt) => (
                    <button key={opt} type="button" disabled={busy} aria-pressed={answers[q.id] === opt} style={pillStyle(answers[q.id] === opt)}
                      onClick={() => setAnswer(q.id, answers[q.id] === opt ? '' : opt)}>
                      {opt}
                    </button>
                  ))}
                </div>
              ) : q.type === 'choice' ? (
                <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap', marginTop: 2 }}>
                  {q.options.map((opt) => (
                    <button key={opt} type="button" disabled={busy} aria-pressed={answers[q.id] === opt} style={pillStyle(answers[q.id] === opt)}
                      onClick={() => setAnswer(q.id, answers[q.id] === opt ? '' : opt)}>
                      {opt}
                    </button>
                  ))}
                </div>
              ) : q.type === 'multi' ? (
                <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap', marginTop: 2 }}>
                  {q.options.map((opt) => {
                    const active = Array.isArray(answers[q.id]) && answers[q.id].includes(opt)
                    return (
                      <button key={opt} type="button" disabled={busy} aria-pressed={active} style={pillStyle(active)}
                        onClick={() => toggleMulti(q.id, opt)}>
                        {active ? '✓ ' : ''}{opt}
                      </button>
                    )
                  })}
                </div>
              ) : (
                <input
                  id={`hil-q-${item.id}-${q.id}`}
                  type="text"
                  value={answers[q.id] || ''}
                  disabled={busy}
                  onChange={e => setAnswer(q.id, e.target.value)}
                  placeholder={q.placeholder || t('personItem.answerInputPlaceholder')}
                  style={{
                    width: '100%', fontSize: 11.5, padding: '6px 8px', borderRadius: 6,
                    border: '1px solid var(--border)', background: 'var(--surface)', color: 'var(--text-primary)',
                  }}
                />
              )}
            </div>
          ))}
          <textarea
            rows={2}
            value={reply}
            disabled={busy}
            onChange={e => { setSent(false); setReply(e.target.value) }}
            onKeyDown={onTextareaKeyDown}
            placeholder={t('personItem.extraNotePlaceholder')}
            style={{ width: '100%', fontSize: 11.5, padding: '6px 8px', borderRadius: 6, border: '1px solid var(--border)', background: 'var(--surface)', color: 'var(--text-primary)', resize: 'vertical' }}
          />
          <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
            <button type="submit" className="btn btn-primary btn-sm" disabled={busy || !compiledFormReply}>
              <Send size={11} aria-hidden="true" /> {busy ? t('personItem.sending') : t('personItem.submitAnswersAndResume')}
            </button>
            {hasPendingApprovals && (
              <>
                <button type="button" className="btn btn-ghost btn-sm" disabled={busy}
                  onClick={() => bulkApprovalAction('approve')}>
                  <Check size={11} aria-hidden="true" /> {t('personItem.approveAll')}
                </button>
                <button type="button" className="btn btn-ghost btn-sm" disabled={busy} style={{ color: 'var(--red)' }}
                  onClick={() => bulkApprovalAction('reject')}>
                  <X size={11} aria-hidden="true" /> {t('personItem.rejectAll')}
                </button>
              </>
            )}
            <button type="button" className="btn btn-ghost btn-sm" disabled={busy} onClick={() => onDismiss?.(item.id)}>
              {t('personItem.dismiss')}
            </button>
            {sent && <span style={{ fontSize: 11, color: 'var(--green-neon)' }}>{t('personItem.replySent')}</span>}
            {err && <span role="alert" style={{ fontSize: 11, color: 'var(--red)' }}>{err}</span>}
          </div>
        </form>
      )}

      {!hasInteractiveQuestions && (
        <>
          <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
            {hasPendingApprovals && (
              <>
                <button type="button" className="btn btn-primary btn-sm" disabled={busy}
                  onClick={() => bulkApprovalAction('approve')}>
                  <Check size={11} aria-hidden="true" /> {t('personItem.approveAll')}
                </button>
                <button type="button" className="btn btn-ghost btn-sm" disabled={busy} style={{ color: 'var(--red)' }}
                  onClick={() => bulkApprovalAction('reject')}>
                  <X size={11} aria-hidden="true" /> {t('personItem.rejectAll')}
                </button>
              </>
            )}
            <button type="button" className="btn btn-ghost btn-sm" disabled={busy} onClick={() => onDismiss?.(item.id)}>
              {t('personItem.dismiss')}
            </button>
          </div>
          {canReply && (
            <form onSubmit={submit} style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
              <textarea
                rows={2}
                value={reply}
                disabled={busy}
                onChange={e => { setSent(false); setReply(e.target.value) }}
                onKeyDown={onTextareaKeyDown}
                placeholder={t('personItem.replyPlaceholder')}
                style={{ width: '100%', fontSize: 11.5, padding: '6px 8px', borderRadius: 6, border: '1px solid var(--border)', background: 'var(--surface)', color: 'var(--text-primary)', resize: 'vertical' }}
              />
              <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                <button type="submit" className="btn btn-ghost btn-sm" disabled={busy || !reply.trim()}>
                  <Send size={11} aria-hidden="true" /> {busy ? t('personItem.sending') : t('personItem.sendAndResume')}
                </button>
                {sent && <span style={{ fontSize: 11, color: 'var(--green-neon)' }}>{t('personItem.replySent')}</span>}
                {err && <span role="alert" style={{ fontSize: 11, color: 'var(--red)' }}>{err}</span>}
              </div>
            </form>
          )}
        </>
      )}
    </div>
  )
}

export function PersonItemsInbox({ onNavigate } = {}) {
  const { t } = useTranslation()
  const { items, answer, review, expand, openAgent, refresh } = usePersonItemsContext()
  const [dismissed, setDismissed] = useState(() => new Set())
  const visible = items.filter(it => !dismissed.has(it.id))
  const dismiss = (id) => setDismissed(prev => new Set([...prev, id]))
  const keep = useKeepFocus(visible.length, () => document.querySelector('[data-testid="person-inbox"]'))
  if (visible.length === 0) return null
  return (
    <section className="pi-inbox" tabIndex={-1} data-testid="person-inbox" aria-label={t('personItem.inboxLabel')}>
      <div className="pi-inbox-head">
        <BellRing size={12} aria-hidden="true" />
        <span>{t('personItem.inboxTitle', { count: visible.length })}</span>
        <MuteToggle />
      </div>
      {visible.map(it => it.kind === 'pursuit_waiting' && it.sessionId > 0
        ? <PursuitWaitCard key={it.id} item={it} onOpenAgent={openAgent} onAnswered={refresh} />
        : isPlan(it)
        ? <PersonCard key={it.id} item={it} onAnswer={keep(answer)} onReview={it => review(it.id)} onExpand={expand} onOpenAgent={openAgent} showMute={false} />
        : (it.kind === 'boss_paused' || it.kind === 'stalled_mission' || it.kind === 'child_stuck')
        ? <PausedAgentCard key={it.id} item={it} onOpenAgent={openAgent} onNavigate={onNavigate} onReplied={refresh} onDismiss={dismiss} />
        : (
          <div className="pi-row" key={it.id} data-kind={it.kind} style={{ flexDirection: 'column', alignItems: 'stretch', gap: 6 }}>
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
              <span className="pi-row-text">{it.kind === 'blocked_task' && it.taskId > 0
                ? t('personItem.blockedTask', { id: it.taskId, title: it.taskTitle || '' })
                : t('personItem.otherKind', { kind: it.kind })}</span>
              <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                <button type="button" className="btn btn-ghost btn-sm" onClick={() => dismiss(it.id)}>
                  {t('personItem.dismiss')}
                </button>
                {openAgent && (it.conversationId || it.leadConversationId) && (
                  <button type="button" className="btn btn-ghost btn-sm" onClick={() => openAgent({ ...it, conversationId: it.conversationId || it.leadConversationId })}>
                    <ExternalLink size={11} aria-hidden="true" /> {t('personItem.openAgent')}
                  </button>
                )}
              </div>
            </div>
            {it.blockedWhy && (
              <div style={{ fontSize: 11.5, color: 'var(--text-secondary)', whiteSpace: 'pre-wrap', padding: '6px 8px', borderRadius: 6, background: 'rgba(255,255,255,0.03)', border: '1px solid var(--border)' }}>
                {it.blockedWhy}
              </div>
            )}
          </div>
        ))}
    </section>
  )
}
