import { Children, createContext, isValidElement, useContext, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import ReactMarkdown from 'react-markdown'
import remarkGfm from 'remark-gfm'
import { ImageOff, Copy, Check } from 'lucide-react'
import { api } from '../../services/api.js'
import { classifyUrl, isUserGesture, disguisedHost, codeLooksLikePath, remarkChatPaths } from './chatLinks.js'
import { copyToClipboard } from './toolCardUtils.js'
import { ChatPathChip } from './ChatPathChip.jsx'
import ErrorBoundary from '../ErrorBoundary.jsx'
import { markdownTooDeep } from './markdownGuard.js'
import { AppLink, AppNavContext } from './ChatAppLink.jsx'
import { parseAppLink, appLinkUrlTransform, remarkChatAppMentions } from './chatAppLinks.js'
import { chatBlockFor } from './blocks/ChatBlock.jsx'
import { htmlViewForPre } from './htmlView.jsx'
import { ChatHosts } from './ChatHosts.jsx'
import i18nOr from '../../lib/i18nOr.js'

// Only http(s) URLs without credentials ever open (see classifyUrl); anything
// else (javascript:, data:, file:, mailto:, custom schemes, schemeless) is
// rendered inert. App.OpenURL does no validation itself, so this is the app's
// own gate. Parsed with NO base so a relative href can never resolve into an
// allowed scheme it never had: the value checked is the value opened.
export function isAllowedURL(href) {
  return classifyUrl(href).ok
}

function openApproved(url) {
  const c = classifyUrl(url)
  if (c.ok) api.openURL(c.url)
}

const InPre = createContext(false)

// At most this many path lookups per message; later path-looking pieces stay
// plain text. The budget is per ChatMarkdown, handed out once per chip.
const MAX_LOOKUPS_PER_MESSAGE = 30
const LookupBudget = createContext(null)

// nodeText: the visible text of React children, nested elements included.
function nodeText(node) {
  if (node == null || typeof node === 'boolean') return ''
  if (typeof node === 'string' || typeof node === 'number') return String(node)
  if (Array.isArray(node)) return node.map(nodeText).join('')
  if (isValidElement(node)) return nodeText(node.props.children)
  return Children.toArray(node).map(nodeText).join('')
}

function MdLink({ href, children, ...rest }) {
  const { t } = useTranslation()
  const budget = useContext(LookupBudget)
  // A monoagent:// link goes to the app, never the browser: its own branch,
  // with no host suffix (classifyUrl still refuses the scheme).
  if (parseAppLink(href)) return <AppLink href={href} budget={budget} mention={rest['data-chat-mention'] === 'true'}>{children}</AppLink>
  const c = classifyUrl(href)
  if (!c.ok) {
    return (
      <span title={t('chatLinks.blocked')} style={{ color: '#94a3b8', textDecoration: 'underline dotted', cursor: 'default' }}>
        {children}
      </span>
    )
  }
  const text = nodeText(children).trim()
  const fake = disguisedHost(text, href)
  const go = (e) => { e.preventDefault(); if (!isUserGesture(e)) return; openApproved(href) }
  // Whatever the text says, the destination host is shown beside it unless
  // the text is the URL itself.
  const showHost = text !== href && text !== c.url
  return (
    <>
      <a href={c.url} title={`${t('chatLinks.openInBrowser')}: ${c.url}`} onClick={go} onAuxClick={go}
        style={{ color: '#00b4d8', textDecoration: 'underline' }}>
        {children}
      </a>
      {showHost && (
        <span style={{ color: fake ? '#f59e0b' : '#94a3b8', fontSize: '0.9em' }}
          title={fake ? t('chatLinks.disguised', { shown: fake, host: c.host }) : t('chatLinks.opensHost', { host: c.host })}> ({c.host})</span>
      )}
    </>
  )
}

// Fence order: a chat block type (see ./blocks) renders as that block, then an
// html-view (opt-in, off by default) as a sandboxed frame; anything else, or
// an invalid block, stays the ordinary code block.
function MdPre({ children, node, ...rest }) {
  const plain = <MdCodePre {...rest}>{children}</MdCodePre>
  return chatBlockFor(children, node, plain) || htmlViewForPre(children) || plain
}

function MdCodePre({ children, ...rest }) {
  const { t } = useTranslation()
  const [copied, setCopied] = useState(false)
  const ref = useRef(null)
  const timerRef = useRef(null)
  useEffect(() => () => clearTimeout(timerRef.current), [])
  const copy = () => {
    copyToClipboard(ref.current?.textContent || '')
    setCopied(true)
    clearTimeout(timerRef.current)
    timerRef.current = setTimeout(() => setCopied(false), 1500)
  }
  // overflow:auto bounds a huge single code line to this block's own
  // scrollbar rather than blowing out the panel's layout.
  return (
    <div style={{ position: 'relative', margin: '0.35em 0', maxWidth: '100%' }}>
      <pre ref={ref} style={{ background: '#020509', border: '1px solid #1e3a4f', borderRadius: 6, padding: '8px 56px 8px 8px', overflow: 'auto', margin: 0, maxWidth: '100%' }} {...rest}>
        <InPre.Provider value>{children}</InPre.Provider>
      </pre>
      <button type="button" onClick={copy} title={t('chatLinks.copyCode')} aria-label={t('chatLinks.copyCode')}
        style={{ position: 'absolute', top: 4, right: 4, display: 'inline-flex', alignItems: 'center', gap: 3, background: 'rgba(10,16,24,0.85)', border: '1px solid #1e3a4f', borderRadius: 4, padding: '1px 5px', cursor: 'pointer', color: copied ? '#34d399' : '#94a3b8', fontFamily: 'var(--font-mono)', fontSize: 9 }}>
        {copied ? <Check size={10} /> : <Copy size={10} />}{copied ? t('chatLinks.copied') : t('chatLinks.copy')}
      </button>
    </div>
  )
}

const codeStyle = { background: '#020509', padding: '1px 4px', borderRadius: 3 }

// Never auto-fetch remote Markdown images — no <img> is ever rendered, so the
// browser never issues the request itself. A same-scheme-gated link lets the
// user open it explicitly instead. Shared with FileViewerModal, CaptureViewerModal
// and PersonItemViews so all untrusted Markdown surfaces enforce the same rule.
export function SafeMarkdownImage({ src, alt }) {
  return (
    <span style={{ display: 'inline-flex', alignItems: 'center', gap: 4, padding: '1px 6px', border: '1px dashed rgba(148,163,184,0.4)', borderRadius: 4, color: '#94a3b8', fontSize: 10, verticalAlign: 'middle' }}>
      <ImageOff size={11} />
      {alt || i18nOr('ui7Chat.image_alt')}
      {isAllowedURL(src) && (
        <a href={src} title={i18nOr('ui7Chat.open_in_browser', { url: src })} onClick={(e) => { e.preventDefault(); if (!isUserGesture(e)) return; openApproved(src) }} style={{ color: '#00b4d8' }}>{i18nOr('ui7Chat.open_link')}</a>
      )}
    </span>
  )
}

function makeComponents(noPaths) {
  return {
    p: (p) => <p style={{ margin: '0.35em 0' }} {...p} />,
    a: ({ node, href, children, ...rest }) => <MdLink href={href} {...rest}>{children}</MdLink>,
    img: SafeMarkdownImage,
    ul: (p) => <ul style={{ margin: '0.3em 0', paddingLeft: 18 }} {...p} />,
    ol: (p) => <ol style={{ margin: '0.3em 0', paddingLeft: 18 }} {...p} />,
    li: (p) => <li style={{ margin: '0.1em 0' }} {...p} />,
    strong: (p) => <strong style={{ color: '#f1f5f9' }} {...p} />,
    blockquote: (p) => <blockquote style={{ margin: '0.35em 0', paddingLeft: 10, borderLeft: '2px solid #1e3a4f', color: '#94a3b8' }} {...p} />,
    hr: (p) => <hr style={{ border: 'none', borderTop: '1px solid #1e3a4f', margin: '0.5em 0' }} {...p} />,
    code: MdCode(noPaths),
    pre: MdPre,
  }
}

function MdCode(noPaths) {
  return function Code({ node, children, ...rest }) {
    const inPre = useContext(InPre)
    const budget = useContext(LookupBudget)
    const slot = useRef(null)
    const text = typeof children === 'string' ? children : ''
    const fromText = rest['data-chat-path-text'] === 'true'
    const wanted = !inPre && !noPaths && !!text && (fromText || codeLooksLikePath(text))
    if (wanted && slot.current === null) slot.current = !budget || budget.left-- > 0
    if (wanted && slot.current) return <ChatPathChip token={text} fromText={fromText} />
    if (fromText) return <>{text}</>
    return <code style={codeStyle} {...rest}>{children}</code>
  }
}

// Renders an assistant/error message's Markdown. No rehype-raw plugin —
// react-markdown's default behavior already keeps embedded raw HTML as
// literal text, exactly what the plan requires ("raw HTML stays text").
// noPaths: file contents (the preview) name paths relative to themselves, so
// they are not looked up against the chat's folder.
const withPaths = makeComponents(false)
const withoutPaths = makeComponents(true)
const plugins = [remarkGfm, remarkChatPaths, remarkChatAppMentions]
const pluginsNoPaths = [remarkGfm]

const plainStyle = { fontFamily: 'var(--font-mono)', fontSize: 11, lineHeight: 1.55, whiteSpace: 'pre-wrap', wordBreak: 'break-word', margin: 0 }

// Text that is shown as it is: too deeply nested to parse, or a render fault.
function PlainText({ content }) {
  return <pre data-testid="chat-markdown-plain" style={plainStyle}>{content}</pre>
}

export function ChatMarkdown({ content, noPaths = false, onNavigate = null }) {
  useTranslation() // renders again on a language change
  const budget = useRef({ left: MAX_LOOKUPS_PER_MESSAGE })
  if (!content) return null
  if (markdownTooDeep(content)) return <PlainText content={content} />
  return (
    <ErrorBoundary key={content.length} fallback={() => <PlainText content={content} />}>
      <LookupBudget.Provider value={budget.current}>
        <AppNavContext.Provider value={onNavigate}>
          <ChatHosts>
            <div style={{ fontFamily: 'var(--font-mono)', fontSize: 11, lineHeight: 1.55, wordBreak: 'break-word', minWidth: 0, maxWidth: '100%' }}>
              <ReactMarkdown remarkPlugins={noPaths ? pluginsNoPaths : plugins} components={noPaths ? withoutPaths : withPaths} urlTransform={appLinkUrlTransform}>{content}</ReactMarkdown>
            </div>
          </ChatHosts>
        </AppNavContext.Provider>
      </LookupBudget.Provider>
    </ErrorBoundary>
  )
}
