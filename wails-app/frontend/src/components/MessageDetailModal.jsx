import { useEffect, useRef, useState } from 'react'
import { X } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { StatusBadge } from './CommsLinks.jsx'
import { statusTimeline } from '../lib/commsStatus.js'
import SendToCoderButton from './SendToCoderButton.jsx'
import { selectionText } from './SendToCoderApi.js'
import { useEscapeClose } from '../lib/escapeStack.js'
import { buildSafeHtmlSrcDoc } from '../lib/safeHtmlDoc.js'
import i18nOr from '../lib/i18nOr.js'

// The goal is the app's own words; the text to reply to travels only as the
// user's selection (a synced message or thread is never handed to a coder task).
const DRAFT_GOAL = 'Draft a reply to the text in the context folder. Write the draft only; do not send anything.'

// Renders untrusted HTML email content in a sandboxed iframe — no scripts,
// no same-origin access, no top-level navigation. Falls back to <pre> for
// plain-text bodies.
function isLikelyHTML(body) {
  return /<\/?[a-z][\s\S]*>/i.test(body || '')
}

export default function MessageDetailModal({ message, personLabel, onClose }) {
  const overlayRef = useRef(null)
  const [replyText, setReplyText] = useState('')
  const [allowRemoteImages, setAllowRemoteImages] = useState(false)
  const { t } = useTranslation()

  useEffect(() => { setAllowRemoteImages(false); setReplyText('') }, [message?.id])

  useEscapeClose(onClose, !!message)

  if (!message) return null

  const html = isLikelyHTML(message.body)
  const timeline = statusTimeline(message)

  return (
    <div
      ref={overlayRef}
      onClick={(e) => { if (e.target === overlayRef.current) onClose() }}
      style={{
        position: 'fixed', inset: 0, zIndex: 1000,
        background: 'rgba(0,0,0,0.75)',
        display: 'flex', alignItems: 'center', justifyContent: 'center',
      }}
    >
      <div role="dialog" aria-modal="true" aria-label={i18nOr('ui6PagesMsgs.detail')} style={{
        background: '#0d1a26', border: '1px solid #1e3a4f', borderRadius: 12,
        width: 720, maxWidth: '92vw', height: '80vh',
        display: 'flex', flexDirection: 'column',
        boxShadow: '0 20px 60px rgba(0,0,0,0.6)',
        overflow: 'hidden',
      }}>
        {/* Header */}
        <div style={{
          display: 'flex', justifyContent: 'space-between', alignItems: 'flex-start',
          padding: '14px 18px', borderBottom: '1px solid #1e3a4f', gap: 12,
        }}>
          <div style={{ minWidth: 0 }}>
            <div style={{ fontFamily: 'var(--font-mono)', fontSize: 13, color: 'var(--text)', fontWeight: 600, marginBottom: 4 }}>
              {message.subject || i18nOr('ui6PagesMsgs.no_subject')}
            </div>
            <div style={{ display: 'flex', gap: 10, alignItems: 'center', fontFamily: 'var(--font-mono)', fontSize: 11, color: 'var(--text-muted)' }}>
              <span>{personLabel || message.sender}</span>
              <span style={{
                padding: '1px 6px', borderRadius: 4,
                background: 'rgba(0,180,216,0.12)', border: '1px solid rgba(0,180,216,0.3)',
                color: '#00b4d8', fontSize: 9,
              }}>
                {message.source}
              </span>
              {message.sent_at && <span>{message.sent_at.slice(0, 16).replace('T', ' ')}</span>}
            </div>
          </div>
          <button type="button" aria-label={i18nOr('ui6PagesMsgs.close')} onClick={onClose} style={{ background: 'none', border: 'none', cursor: 'pointer', color: '#475569', padding: 2, flexShrink: 0 }}>
            <X size={18} />
          </button>
        </div>

        {timeline.length > 0 && (
          <ol aria-label={t('comms.timeline')} data-testid="status-timeline" style={{
            display: 'flex', flexWrap: 'wrap', gap: 12, alignItems: 'center', listStyle: 'none', margin: 0,
            padding: '8px 18px', borderBottom: '1px solid #1e3a4f',
            fontFamily: 'var(--font-mono)', fontSize: 10, color: 'var(--text-muted)',
          }}>
            {timeline.map((step, i) => (
              <li key={i} style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                <StatusBadge status={step.status} />
                {step.at && <span>{String(step.at).slice(0, 16).replace('T', ' ')}</span>}
              </li>
            ))}
          </ol>
        )}

        {/* Body */}
        <div style={{ flex: 1, overflow: 'hidden', background: '#fff', display: 'flex', flexDirection: 'column' }}>
          {html ? (
            <>
              {!allowRemoteImages && (
                <div style={{
                  display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8,
                  padding: '6px 14px', background: '#0d1a26', borderBottom: '1px solid #1e3a4f',
                  fontFamily: 'var(--font-mono)', fontSize: 11, color: '#94a3b8', flexShrink: 0,
                }}>
                  <span>{i18nOr('ui6PagesViewers.remote_images_blocked')}</span>
                  <button
                    type="button"
                    onClick={() => setAllowRemoteImages(true)}
                    style={{
                      background: 'rgba(0,180,216,0.12)', border: '1px solid rgba(0,180,216,0.35)',
                      borderRadius: 4, padding: '2px 8px', color: '#00b4d8',
                      fontFamily: 'var(--font-mono)', fontSize: 10, cursor: 'pointer',
                    }}
                  >
                    {i18nOr('ui6PagesViewers.load_images')}
                  </button>
                </div>
              )}
              <iframe
                title="message-body"
                srcDoc={buildSafeHtmlSrcDoc(message.body, { allowRemoteImages })}
                sandbox=""
                style={{ width: '100%', flex: 1, border: 'none' }}
              />
            </>
          ) : (
            <pre style={{
              margin: 0, padding: 18, height: '100%', overflow: 'auto',
              whiteSpace: 'pre-wrap', wordBreak: 'break-word',
              fontFamily: 'var(--font-mono)', fontSize: 12, color: '#111',
              background: '#fff',
            }}>
              {message.body || i18nOr('ui6PagesMsgs.no_content')}
            </pre>
          )}
        </div>

        {/* Draft with coder: sends only what the user selected or pasted here. */}
        <div style={{ padding: '10px 18px', borderTop: '1px solid #1e3a4f', display: 'flex', flexWrap: 'wrap', alignItems: 'flex-start', gap: 8 }}>
          <textarea
            aria-label={i18nOr('ui6PagesMsgs.reply_label')}
            placeholder={i18nOr('ui6PagesMsgs.reply_placeholder')}
            value={replyText}
            onChange={e => setReplyText(e.target.value)}
            rows={2}
            style={{ flex: '1 1 320px', minWidth: 0, resize: 'vertical', fontFamily: 'var(--font-mono)', fontSize: 11, background: 'var(--elevated)', color: 'var(--text)', border: '1px solid var(--border)', borderRadius: 6, padding: 6 }}
          />
          {!html && (
            <button type="button" className="btn btn-ghost btn-sm" onClick={() => {
              const picked = window.getSelection?.()?.toString() || ''
              if (picked.trim()) setReplyText(picked)
            }}>
              {i18nOr('ui6PagesMsgs.use_selection')}
            </button>
          )}
          {replyText.trim() && (
            <SendToCoderButton
              kind="draft-reply"
              label={i18nOr('ui6PagesMsgs.draft_with_coder')}
              goal={DRAFT_GOAL}
              context={() => [selectionText(replyText)]}
              origin={{ page: 'communications', label: i18nOr('ui6PagesMsgs.communications') }}
            />
          )}
        </div>
      </div>
    </div>
  )
}
