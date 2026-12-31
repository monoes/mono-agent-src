import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { unboundText } from './useRunUnbound.js'
import { FolderOpen, Copy, Check, FolderRoot } from 'lucide-react'
import { api, notify } from '../../services/api.js'
import { copyToClipboard } from './toolCardUtils.js'
import { ChatModeSelector } from './ChatModeSelector.jsx'
import { MissionDesktopApps } from './MissionDesktopApps.jsx'
import { OpenEndedStop } from './OpenEndedStop.jsx'
import ShowBossLink from '../agents/ShowBossLink.jsx'
import i18nOr from '../../lib/i18nOr.js'

// Coder conversation header (#203): the CODER badge, the folder the agent
// works in (full path), and Open folder / Copy path. With a `chatMode` (useChatMode)
// it also carries the chat mode selector; before the chat has a folder that is all it shows.

const mono = 'var(--font-mono)'

export function CoderBadge({ small = false }) {
  return (
    <span data-testid="coder-badge" style={{
      fontFamily: mono, fontSize: small ? 7.5 : 8.5, fontWeight: 700, letterSpacing: 1,
      color: '#f59e0b', background: 'rgba(245,158,11,0.08)', border: '1px solid rgba(245,158,11,0.4)',
      borderRadius: 4, padding: small ? '0 4px' : '2px 5px', flexShrink: 0,
    }}>
      CODER
    </span>
  )
}

const iconButton = {
  display: 'flex', alignItems: 'center', gap: 4, flexShrink: 0,
  background: 'transparent', border: '1px solid rgba(0,180,216,0.2)', borderRadius: 5,
  padding: '2px 6px', cursor: 'pointer', color: '#00b4d8', fontFamily: mono, fontSize: 9,
}

// Context window sizes aren't in the protocol: 1M for claude (every current
// claude model has it, and no older one is run) and for a "[1m]"/"-1m" model
// id, else 200k.
export function contextWindowFor(model, runtime) {
  const claude = runtime === 'claude' || /^(claude-|(opus|sonnet|haiku|fable|opusplan)$)/i.test(model || '')
  return claude || /[-\[]1m\b/i.test(model || '') ? 1_000_000 : 200_000
}

const fmtTokens = n => (n >= 1e6 ? `${(n / 1e6).toFixed(2)}M` : n >= 1e3 ? `${(n / 1e3).toFixed(1)}k` : String(n))

// sessionUsage folds a session's turn states into its latest context size and
// the tokens used across every turn and agent (child agents are in the
// per-model figures).
export function sessionUsage(states) {
  let context = 0
  const total = { input: 0, output: 0, cacheRead: 0, cacheCreation: 0 }
  for (const st of states) {
    const u = st?.coderUsage
    if (!u) continue
    if (u.peakContextTokens > 0) context = u.peakContextTokens
    for (const m of Object.values(u.models || {})) {
      for (const k of Object.keys(total)) total[k] += m[k] || 0
    }
  }
  const sum = total.input + total.output + total.cacheRead + total.cacheCreation
  return { context, total, sum }
}

// CoderUsageBar: how full the session's context window is, and the tokens
// used across the whole session by all agents.
export function CoderUsageBar({ states, model, runtime }) {
  useTranslation() // renders again on a language change
  const { context, total, sum } = sessionUsage(states)
  if (!context && !sum) return null
  const window = contextWindowFor(model, runtime)
  const pct = Math.min(100, Math.round((context / window) * 100))
  const color = pct >= 80 ? '#ef4444' : pct >= 60 ? '#f59e0b' : '#00b4d8'
  return (
    <div data-testid="coder-usage" style={{
      padding: '5px 12px', borderBottom: '1px solid rgba(245,158,11,0.1)', display: 'flex', alignItems: 'center', gap: 12,
      flexShrink: 0, fontFamily: mono, fontSize: 9.5, color: 'var(--text-muted)', flexWrap: 'wrap', rowGap: 3,
    }}>
      <div style={{ flex: '1 1 240px', minWidth: 0, display: 'flex', alignItems: 'center', gap: 8 }}
        title={i18nOr('ui7Chat.context_title', { used: context.toLocaleString(), size: window.toLocaleString() })}>
        <span>{i18nOr('ui7Chat.context')}</span>
        <div role="progressbar" aria-label={i18nOr('ui7Chat.context_used')} aria-valuemin={0} aria-valuemax={100} aria-valuenow={pct}
          style={{ flex: 1, minWidth: 60, maxWidth: 220, height: 5, borderRadius: 3, background: 'rgba(255,255,255,0.08)', overflow: 'hidden' }}>
          <div style={{ width: `${pct}%`, height: '100%', background: color, transition: 'width .3s' }} />
        </div>
        <span data-testid="coder-usage-context" style={{ color: '#e2e8f0' }}>{fmtTokens(context)} / {fmtTokens(window)} · {pct}%</span>
      </div>
      <span data-testid="coder-usage-total" style={{ flexShrink: 0 }}
        title={i18nOr('ui7Chat.session_title', { input: total.input.toLocaleString(), output: total.output.toLocaleString(), cacheRead: total.cacheRead.toLocaleString(), cacheWrite: total.cacheCreation.toLocaleString() })}>
        {i18nOr('ui7Chat.session')} <span style={{ color: '#e2e8f0' }}>{fmtTokens(sum)}</span> {i18nOr('ui7Chat.tokens')}
      </span>
    </div>
  )
}

export function CoderHeader({ cwd, chatMode, openEnded, desktop }) {
  const { t } = useTranslation()
  const [copied, setCopied] = useState(false)
  if (!cwd && !(chatMode && (chatMode.state || chatMode.error))) return null
  const openFolder = () => {
    Promise.resolve(api.openPathWithOS(cwd)).catch(e => notify('coder', i18nOr('ui7Chat.open_failed', { path: cwd, error: String(e) })))
  }
  const copy = () => {
    copyToClipboard(cwd)
    setCopied(true)
    setTimeout(() => setCopied(false), 1500)
  }
  return (
    <div data-testid="coder-header" style={{
      padding: '6px 12px', borderBottom: '1px solid rgba(245,158,11,0.15)', background: 'rgba(245,158,11,0.03)',
      display: 'flex', alignItems: 'center', gap: 8, flexShrink: 0, flexWrap: 'wrap',
    }}>
      {cwd && <CoderBadge />}
      {chatMode && <ChatModeSelector chatMode={chatMode} />}
      {chatMode?.state?.mode === 'mission' && desktop && <MissionDesktopApps desktop={desktop} locked={!!chatMode.state.locked} />}
      {chatMode && openEnded && <OpenEndedStop chatMode={chatMode} {...openEnded} />}
      {(openEnded?.unboundWarning || openEnded?.unboundUnknown) && (
        <span role="status" data-testid="open-unbound-chip" title={openEnded.unboundWarning || ''} style={{ fontFamily: mono, fontSize: 10, fontWeight: 700, color: openEnded.unboundWarning ? '#fff' : '#1a1a1a', background: openEnded.unboundWarning ? '#b91c1c' : 'var(--yellow)', borderRadius: 4, padding: '2px 6px' }}>
          {openEnded.unboundWarning ? unboundText(t, openEnded.unboundWarning) : t('openStart.unboundUnknown')}
        </span>
      )}
      {chatMode && openEnded?.runExists === true && <ShowBossLink {...(openEnded.onShowBoss || {})} />}
      {cwd && <><span title={cwd} data-testid="coder-cwd" style={{
        flex: '1 1 160px', minWidth: 0, fontFamily: mono, fontSize: 10, color: '#e2e8f0',
        overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap', direction: 'rtl', textAlign: 'left',
      }}>
        {/* rtl keeps the folder name visible when the path is cut; the
            bdi stops it from reordering the path's own characters. */}
        <bdi>{cwd}</bdi>
      </span>
      <button type="button" onClick={openFolder} title={i18nOr('ui7Chat.open_folder_title')} style={iconButton}>
        <FolderOpen size={10} /> {i18nOr('ui7Chat.open_folder')}
      </button>
      <button type="button" onClick={copy} title={i18nOr('ui7Chat.copy_path')} aria-label={i18nOr('ui7Chat.copy_path')} style={iconButton}>
        {copied ? <Check size={10} /> : <Copy size={10} />}
      </button></>}
    </div>
  )
}

// The init files worth naming per runtime; `monomind init` creates a few
// hundred more (skills, helpers, …), which stay behind a "show all".
const KEY_INIT_FILES = {
  claude: ['CLAUDE.md', '.claude/settings.json', '.mcp.json'],
  codex: ['AGENTS.md', '.codex/config.toml'],
  opencode: ['AGENTS.md', 'opencode.json'],
  kimicode: ['AGENTS.md', '.kimi-code/mcp.json'],
  antigravity: ['GEMINI.md', '.gemini/settings.json'],
  cline: ['.clinerules/monomind.md', 'AGENTS.md'],
  aider: ['CONVENTIONS.md', '.aider.conf.yml'],
}

// keyInitFiles is a runtime's key init files. Every runtime without its own
// list (pi, dsh, grok, copilot, qwen, crush, …) gets AGENTS.md alone —
// `monomind init --target agents`, or mono-agent's own fallback — never
// Claude's setup.
export function keyInitFiles(runtime) {
  return KEY_INIT_FILES[runtime] || ['AGENTS.md']
}

// initSummary names the key files created and counts the rest.
export function initSummary(created, runtime = 'claude') {
  const key = keyInitFiles(runtime).filter(f => created.includes(f))
  const shown = key.length ? key : created.slice(0, 3)
  const more = created.length - shown.length
  return shown.join(', ') + (more > 0 ? ` ${i18nOr('ui7Chat.init_more', { n: more })}` : '')
}

// CoderInitNote reports the coder root a coder chat was started in,
// from `coder workspace root`'s JSON; runtime picks the files to name.
export function CoderInitNote({ workspace, runtime = 'claude' }) {
  useTranslation() // renders again on a language change
  const created = workspace?.init?.created || []
  return (
    <div data-testid="coder-init-note" style={{
      display: 'flex', alignItems: 'flex-start', gap: 6, margin: '0 0 8px', padding: '6px 8px', borderRadius: 6,
      background: 'rgba(0,180,216,0.05)', border: '1px solid rgba(0,180,216,0.15)',
      fontFamily: mono, fontSize: 9.5, color: 'var(--text-muted)', lineHeight: 1.5, wordBreak: 'break-all',
    }}>
      <FolderRoot size={11} color="#00b4d8" style={{ flexShrink: 0, marginTop: 1 }} />
      <span>
        {i18nOr(workspace?.created ? (workspace?.profile ? 'ui7Chat.created_profile_folder' : 'ui7Chat.created_coder_root') : 'ui7Chat.working_in')}{' '}
        <span style={{ color: '#e2e8f0' }}>{workspace?.path}</span>
        {created.length > 0 && <>{' '}{i18nOr('ui7Chat.init_created', { files: initSummary(created, runtime) })}</>}
        {workspace?.git && <>{' '}{i18nOr('ui7Chat.git_repo')}</>}
        {created.length > keyInitFiles(runtime).length && (
          <details style={{ marginTop: 3 }}>
            <summary style={{ cursor: 'pointer' }}>{i18nOr('ui7Chat.show_all', { n: created.length })}</summary>
            <div data-testid="coder-init-all" style={{ maxHeight: 160, overflow: 'auto', whiteSpace: 'pre-wrap' }}>{created.join('\n')}</div>
          </details>
        )}
      </span>
    </div>
  )
}
