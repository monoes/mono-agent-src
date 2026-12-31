import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Minimize2, X, ChevronUp, ChevronDown } from 'lucide-react'
import { api, notify } from '../../services/api.js'
import { useMissionDesktop } from '../chat/MissionDesktopApps.jsx'
import { CoderHeader, CoderBadge } from '../chat/CoderHeader.jsx'
import { FolderSetupNotice } from '../chat/FolderSetupNotice.jsx'
import { ChatModeChip } from '../chat/ChatModeSelector.jsx'
import { useChatMode } from '../chat/useChatMode.js'
import { OpenStartForm } from '../chat/OpenStartForm.jsx'
import { FetchedAccessWarning } from '../chat/ChatWarnings.jsx'
import { folderName } from '../chat/useCoderMode.js'
import { runtimeLabel } from '../../lib/runtimeLabels.js'
import { CoderChatView } from './CoderChatView.jsx'
import { PaneSettings, SettingsButton } from './PaneSettings.jsx'
import { useVerifiedAccess } from './useChatPaneData.js'
import { ChatTitle } from './ChatTitle.jsx'
import { chatAccessApi } from '../../lib/chatAccessApi.js'
import { isAccess, isCoderAccess, isConfinedTask } from '../../lib/chatAccess.js'
import { useCoderConversation } from './useCoderConversation.js'
import { useRunExists } from '../chat/useRunExists.js'
import { useRunUnbound } from '../chat/useRunUnbound.js'
import { ChatResetBar } from '../chat/ChatResetBar.jsx'
import { COMPACT_PROMPT, compactSummary, compactSeed } from '../../lib/chatCompact.js'
import { TaskHeaderCard } from './TaskHeaderCard.jsx'
import { shouldCollapseOnBackdrop } from '../../lib/coderBubbles.js'
import { LEAD_ID, initialStage } from '../../lib/orgStage.js'
import { LitePaneHeader } from './LitePaneHeader.jsx'
import { OpenRunNotice, firstTurnFailedIn } from '../chat/OpenRunNotice.jsx'
import { useFirstTurnWatch } from '../chat/useFirstTurnWatch.js'
import { orbitOf, bossOf, frontDeskOf, activeBoss, runRoster, orbitState } from '../../lib/sessionOrbit.js'
import { sessionTree } from '../../lib/taskSessionModel.js'
import { RunRoster } from './RunRoster.jsx'
import { RoleChat } from './RoleChat.jsx'
import { OrgStage } from '../stage/OrgStage.jsx'
import { StageDrawer } from '../stage/StageDrawer.jsx'
import './bubbles.css'
import { isModalOpenAbove } from './modalAbove.js'
import { underOnboarding } from '../../lib/underOnboarding.js'
import i18nOr from '../../lib/i18nOr.js'

const ORBIT_TO_STAGE_STATUS = {
  running: 'working',
  waiting: 'waiting_user',
  paused: 'waiting_user',
  done: 'done',
  failed: 'failed',
  stopped: 'cancelled',
  idle: 'idle',
}

// mergeSessionTreeIntoStage adds spawned child task sessions (mission_session_spawn)
// below this conversation into the OrgStage graph so they appear on the canvas just
// like org_spawn workers, and clicking one opens its chat.
function mergeSessionTreeIntoStage(baseStage, orbitSessions, conversationId) {
  if (!conversationId || !Array.isArray(orbitSessions) || orbitSessions.length === 0) return baseStage
  const roots = sessionTree(orbitSessions.filter(s => s && !s.archived))
  const findByConv = (nodes) => {
    const stack = [...nodes]
    while (stack.length) {
      const n = stack.shift()
      if (n.session?.conversation_id === conversationId) return n
      stack.unshift(...(n.children || []))
    }
    return null
  }
  const root = findByConv(roots)
  if (!root || !root.children?.length) return baseStage
  const src = baseStage || initialStage()
  const nodes = { ...src.nodes }
  const order = [...(src.order || [LEAD_ID])]
  const edges = [...(src.edges || [])]
  const walk = (children, parentStageId) => {
    for (const child of children) {
      const s = child.session
      const id = `session-${s.id}`
      if (!nodes[id]) {
        const st = orbitState(s)
        const title = String(s.title || '').trim() || `#${s.id}`
        nodes[id] = {
          id,
          parentId: parentStageId,
          role: title,
          status: ORBIT_TO_STAGE_STATUS[st] || 'idle',
          cost: Number(s.spent_usd) || 0,
          toolCount: Number(s.counts?.done) || 0,
          fileCount: Number(s.counts?.total) || 0,
          calls: [],
          parts: [],
          messages: [],
          files: [],
          leases: [],
          tokens: { in: 0, out: 0 },
          sessionCircle: {
            id: s.id,
            conversationId: s.conversation_id || '',
            title,
            state: st,
          },
        }
        order.push(id)
        edges.push({ from: parentStageId, to: id })
      }
      if (child.children?.length) walk(child.children, id)
    }
  }
  walk(root.children, LEAD_ID)
  return { ...src, nodes, order, edges }
}

const mono = 'var(--font-mono)'
const chip = { fontFamily: mono, fontSize: 9.5, color: 'var(--text-muted)', border: '1px solid var(--border)', borderRadius: 999, padding: '1px 7px', whiteSpace: 'nowrap' }
const CLOSE_MS = 170

// isModalOpen reports whether a dialog is open on top of the overlay
// (ConfirmDialog renders role="dialog" aria-modal="true").
function isModalOpen() {
  return isModalOpenAbove()
}

// shownTurn is the turn the stage shows: the running one, else the last
// finished one.
function shownTurn(conv) {
  if (conv.streaming) return { state: conv.liveTurn, turnId: conv.activeTurnId, isLive: true }
  for (let i = conv.messages.length - 1; i >= 0; i--) {
    const m = conv.messages[i]
    if (m.role === 'turn') return { state: m.state, turnId: m.turnId, isLive: false }
  }
  return null
}

// chatAgentOf is the agent whose rows the chat keeps when a node is
// selected: a native subagent's rows live under the worker that called it.
function chatAgentOf(stage, id) {
  let cur = stage?.nodes?.[id]
  while (cur && cur.native && cur.parentId) cur = stage.nodes[cur.parentId]
  return cur ? cur.id : id
}

function prefersReducedMotion() {
  return typeof window !== 'undefined' && !!window.matchMedia?.('(prefers-reduced-motion: reduce)').matches
}

// CoderChatOverlay is an expanded coder bubble (#227): the org stage on
// top, the chat below, over a dimmed backdrop. A click on the backdrop,
// Esc, or the collapse button shrinks it back into its bubble; none of
// them stop a running turn; the × closes the chat (onCloseChat, which
// asks first when a turn is running). originRect is the bubble's screen rectangle, so
// the overlay grows out of it.
export function CoderChatOverlay({ bubble, store, originRect, onCollapse, onCloseChat, onNavigate, onOpenArtifact, titleOf = folderName, orbitSessions = [], onOpenAgent, onChanged }) {
  const { t } = useTranslation()
  // A lite pane is an agent opened from an orbit: its own simple pane, nothing to configure.
  const lite = !!bubble.lite
  const view = store.getView(bubble.key)
  const [closing, setClosing] = useState(false)
  const [narrow, setNarrow] = useState(() => typeof window !== 'undefined' && window.innerWidth < 640)
  const [stageRatio, setStageRatio] = useState(view.stageRatio ?? 0.35)
  const [stageCollapsed, setStageCollapsed] = useState(!!view.stageCollapsed)
  const [draft, setDraft] = useState(view.draft || '')
  const [setup, setSetup] = useState(view.setup || { workspace: { kind: 'root' }, runtime: '', model: '', effort: '' })
  const [selectedAgent, setSelectedAgent] = useState(null)
  const [roleId, setRoleId] = useState(null) // the role of an open-ended run opened in the chat area (its session id); null is the front desk
  const selectedRef = useRef(null)
  const bodyRef = useRef(null)
  const pressOnBackdrop = useRef(false)
  const chatModeRef = useRef(null)
  const desktopRef = useRef(null)

  // create makes the conversation for a draft's first message, at the access
  // level, runtime, model and effort picked in its setup (ChatSetup). Above
  // scoped it works in a folder: the one picked, else the profile's default.
  const create = useCallback(async () => {
    const runtime = setup.runtime
    const access = isAccess(setup.access) ? setup.access : 'scoped'
    let cwd = ''
    let workspace = null
    if (isCoderAccess(access)) {
      cwd = setup.workspace?.kind === 'folder' ? setup.workspace.path : ''
      if (!cwd) {
        workspace = await api.coderWorkspaceDefault(runtime)
        cwd = workspace.path
      }
    }
    // The chat mode chosen before the first message goes to the CLI with the conversation, which sets it there: no
    // separate write, and no first message that can run before it.
    const chosenMode = chatModeRef.current?.pendingMode() || '' // '' is off, which is what a chat without a mode is
    const made = await chatAccessApi.create('general', runtime, setup.model, setup.effort || '', access, cwd, ...(chosenMode ? [chosenMode] : []))
    // A mission's desktop apps are set before its first message, like its mode.
    if (chosenMode === 'mission') await desktopRef.current?.apply(made.id)
    const bound = {
      id: made.id, cwd: made.cwd || cwd, model: made.model || setup.model, runtime: made.runtimeId || runtime,
      access: isAccess(made.access) ? made.access : access, verified: isAccess(made.access), effort: made.effort || setup.effort || '', orgMode: made.orgMode || '',
    }
    store.bindConversation(bubble.key, bound)
    return { ...bound, workspace }
  }, [setup, store, bubble.key])
  // A conversation's level counts once the backend has said it; a cached one is a hint only.
  const verify = useVerifiedAccess(bubble, store)
  const access = bubble.conversationId ? (bubble.verified ? bubble.access : '') : (setup.access || '')
  const chatMode = useChatMode(bubble.conversationId, isCoderAccess(access), access, () => store.patchBubble(bubble.key, { orgMode: 'dynamic' }))
  chatModeRef.current = chatMode
  const desktop = useMissionDesktop(bubble.conversationId, chatMode.state?.mode === 'mission')
  desktopRef.current = desktop
  // What is typed here is steering, never a plain turn: in the chat of a run that is going (mode open, its boss open) it goes to
  // the boss behind the chat; in a boss's own conversation (opened from the orbit) it goes to the chat that boss stands behind.
  const bossPane = bubble.conversationId ? (orbitSessions || []).find(s => s?.boss === true && s.conversation_id === bubble.conversationId) : null
  const steerChat = bossPane ? frontDeskOf(bossPane)
    : (chatMode.state?.mode === 'open' && bubble.conversationId && bossOf(orbitSessions, bubble.conversationId, { open: true }) ? bubble.conversationId : '')
  const confined = isConfinedTask({ kind: bubble.taskKind || view.task?.kind })
  const [settingsOpen, setSettingsOpen] = useState(false)
  const settingsBtn = useRef(null)
  const settingsOpenRef = useRef(false)
  settingsOpenRef.current = settingsOpen
  const closeSettings = useCallback(() => { setSettingsOpen(false); settingsBtn.current?.focus?.() }, [])
  const conv = useCoderConversation({ conversationId: bubble.conversationId, create, access })
  // The open-ended start: a chat that does not exist yet is described to the start ({spec}) and made by it only after the person
  // said yes, so a declined start leaves no chat; the chat it made comes back (onChat) and becomes this bubble's chat.
  const [openStarted, setOpenStarted] = useState(false)
  const [openRun, setOpenRun] = useState(view.openRun || null) // what the start said, kept after the form is gone and across a collapse: {firstTurnFailed}
  useEffect(() => { store.setView(bubble.key, { openRun }) }, [store, bubble.key, openRun])
  // The first turn was only queued when the start answered; the host can still refuse it, and the notice then appears too.
  useFirstTurnWatch(!!openRun?.watch,
    reason => setOpenRun({ firstTurnFailed: true, reason }),
    () => setOpenRun(r => (r ? { ...r, watch: false } : r)))
  // Sticky: the form stays mounted while its start is in flight and the made chat's mode is read again, so the answer is not lost.
  const [openEntry, setOpenEntry] = useState(false)
  useEffect(() => { if (chatMode.state?.mode === 'open') setOpenEntry(true) }, [chatMode.state?.mode])
  useEffect(() => { if (!bubble.conversationId && chatMode.state && chatMode.state.mode !== 'open') setOpenEntry(false) }, [bubble.conversationId, chatMode.state])
  const getOpenChat = useCallback(() => {
    if (bubble.conversationId) return { id: bubble.conversationId }
    const cwd = setup.workspace?.kind === 'folder' ? setup.workspace.path : ''
    return { spec: { runtime: setup.runtime || 'claude', model: setup.model || '', effort: setup.effort || '', access: isCoderAccess(setup.access) ? setup.access : 'full', cwd } }
  }, [bubble.conversationId, setup])
  const onOpenChat = useCallback(made => {
    setOpenEntry(true)
    store.bindConversation(bubble.key, {
      id: made.id, cwd: made.cwd || '', model: made.model || setup.model, runtime: made.runtimeId || setup.runtime,
      access: isAccess(made.access) ? made.access : 'full', verified: isAccess(made.access), effort: made.effort || setup.effort || '', orgMode: made.orgMode || '',
    })
  }, [store, bubble.key, setup])
  // Stop of an open-ended run: shown for an open-ended chat or while the profile has a run; a Stop leaves its message in the transcript.
  // A new open-ended chat asks too: with no run yet there is nothing to stop.
  const runExists = useRunExists(isCoderAccess(access) && (!!bubble.conversationId || chatMode.state?.mode === 'open'))
  const unbound = useRunUnbound(runExists)
  const addSystemNotice = conv.addSystemNotice
  const onRunStopped = useCallback(message => { if (message) addSystemNotice(message); setOpenRun(null); Promise.resolve().then(chatMode.refresh).catch(() => {}) }, [addSystemNotice, chatMode.refresh, setOpenRun])
  // The first message locks the mode: ask the CLI again as soon as the chat has one, not at the next poll.
  const hasMessages = conv.messages.length > 0
  const refreshChatMode = chatMode.refresh
  useEffect(() => {
    if (bubble.conversationId && hasMessages) Promise.resolve().then(refreshChatMode).catch(() => {})
  }, [bubble.conversationId, hasMessages, refreshChatMode])

  // Clear / Compact: the bubble goes back to a draft in the same folder and
  // model, so the next message starts a new conversation. Compact first asks
  // the agent for a summary and opens the new conversation with it.
  const [seed, setSeed] = useState('')
  const compactPending = useRef(false)
  const startFresh = useCallback(() => {
    if (!conv.reset()) return false
    setSetup(s => ({
      ...s,
      workspace: bubble.cwd ? { kind: 'folder', path: bubble.cwd } : s.workspace,
      runtime: bubble.runtime || s.runtime, model: bubble.model || s.model, effort: bubble.effort || s.effort,
      access: bubble.access || s.access,
    }))
    store.unbindConversation(bubble.key)
    setOpenEntry(false); setOpenStarted(false)
    return true
  }, [conv, bubble, store])
  const compact = useCallback(() => {
    if (!conv.conversationId || conv.streaming) return
    compactPending.current = true
    conv.send(COMPACT_PROMPT)
  }, [conv])
  const lastMsg = conv.messages[conv.messages.length - 1]
  useEffect(() => {
    if (!compactPending.current || conv.streaming || lastMsg?.role !== 'turn') return
    compactPending.current = false
    const summary = compactSummary(lastMsg.state)
    if (summary && startFresh()) setSeed(summary)
    else notify('chat', i18nOr('ui7Chat.compact_empty'))
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [conv.streaming, lastMsg])
  useEffect(() => {
    if (!seed || bubble.conversationId || conv.conversationId || conv.streaming) return
    setSeed('')
    conv.send(compactSeed(seed))
  }, [seed, bubble.conversationId, conv, conv.streaming])

  // The title is the backend's redacted one, read again after each turn; a raw
  // prompt never becomes a title.
  const wasStreaming = useRef(false)
  useEffect(() => {
    if (wasStreaming.current && !conv.streaming && bubble.conversationId) verify.refresh()
    wasStreaming.current = conv.streaming
    // refresh is stable per conversation.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [conv.streaming])
  useEffect(() => { store.setView(bubble.key, { draft }) }, [store, bubble.key, draft])
  useEffect(() => { store.setView(bubble.key, { setup }) }, [store, bubble.key, setup])
  useEffect(() => { store.setView(bubble.key, { stageRatio, stageCollapsed }) }, [store, bubble.key, stageRatio, stageCollapsed])

  useEffect(() => {
    const onResize = () => setNarrow(window.innerWidth < 640)
    window.addEventListener('resize', onResize)
    return () => window.removeEventListener('resize', onResize)
  }, [])

  // collapse plays the shrink animation, then hands back to the bubble.
  const collapse = useCallback(() => {
    if (closing) return
    if (prefersReducedMotion()) { onCollapse(); return }
    setClosing(true)
    setTimeout(onCollapse, CLOSE_MS)
  }, [closing, onCollapse])

  // Esc closes the settings popover, then an open node drawer, then collapses.
  // It never stops a running turn: a collapsed chat keeps working, and Stop is
  // its own button. Captured on window first, so the assistant panel under the
  // overlay (which also closes on Esc) doesn't react to the same key; an open
  // dialog handles its own Esc.
  useEffect(() => {
    const onKey = (e) => {
      if (e.key !== 'Escape' || isModalOpen() || underOnboarding()) return
      // The title box handles its own Escape (it puts the old name back); the chat stays open.
      if (e.target?.closest?.('[data-title-editor]')) return
      // The History drawer handles its own Escape when focus is inside it, so
      // this overlay stays open (and the key keeps travelling to the drawer).
      if (e.target?.closest?.('[data-testid="history-panel"]')) return
      // The "+N" list of an orbit closes itself first (its own handler stops the key).
      if (e.target?.closest?.('.orbit-more')) return
      e.stopImmediatePropagation()
      if (settingsOpenRef.current) { closeSettings(); return }
      if (selectedRef.current) { setSelectedAgent(null); return }
      collapse()
    }
    window.addEventListener('keydown', onKey, true)
    return () => window.removeEventListener('keydown', onKey, true)
  }, [collapse, closeSettings])

  // Grow out of the bubble: the transform origin is the bubble's center,
  // relative to the overlay's own box.
  const panelRef = useRef(null)
  useLayoutEffect(() => {
    const el = panelRef.current
    if (!el || !originRect) return
    const box = el.getBoundingClientRect()
    el.style.setProperty('--origin-x', `${originRect.left + originRect.width / 2 - box.left}px`)
    el.style.setProperty('--origin-y', `${originRect.top + originRect.height / 2 - box.top}px`)
  }, [originRect])

  // Focus the composer on open; give focus back on close.
  useEffect(() => {
    const prev = document.activeElement
    const ta = panelRef.current?.querySelector('textarea:not([disabled])')
    // No composer yet (a pane still loading): the pane itself takes the focus, so it never stays on the bubble behind it.
    if (ta) ta.focus?.()
    else panelRef.current?.focus?.()
    return () => prev?.focus?.()
  }, [])

  const startDrag = (e) => {
    e.preventDefault()
    const body = bodyRef.current?.getBoundingClientRect()
    if (!body) return
    const onMove = (ev) => setStageRatio(Math.min(0.7, Math.max(0.15, (ev.clientY - body.top) / body.height)))
    const onUp = () => { window.removeEventListener('pointermove', onMove); window.removeEventListener('pointerup', onUp) }
    window.addEventListener('pointermove', onMove)
    window.addEventListener('pointerup', onUp)
  }
  const onDividerKey = (e) => {
    if (e.key === 'ArrowUp') { e.preventDefault(); setStageRatio(r => Math.max(0.15, r - 0.05)) }
    if (e.key === 'ArrowDown') { e.preventDefault(); setStageRatio(r => Math.min(0.7, r + 0.05)) }
  }

  const shown = shownTurn(conv)
  const rawStage = shown?.state?.stage || null
  const stage = mergeSessionTreeIntoStage(rawStage, orbitSessions, bubble.conversationId)
  // Worker ids repeat per turn (w1, w2, …): a selection belongs to the turn
  // the stage shows, and a new turn clears it.
  const shownTurnId = shown?.turnId || ''
  useEffect(() => { setSelectedAgent(null) }, [shownTurnId])
  const selectedNode = selectedAgent ? (stage?.nodes?.[selectedAgent] || null) : null
  selectedRef.current = selectedNode ? selectedAgent : null
  const selectAgent = useCallback(id => {
    const circle = stage?.nodes?.[id]?.sessionCircle
    if (circle) {
      onOpenAgent?.(bubble, circle)
      return
    }
    setSelectedAgent(cur => (cur === id ? null : id))
  }, [stage, onOpenAgent, bubble])
  const agentFilter = selectedNode ? chatAgentOf(stage, selectedNode.id) : null
  const filterName = selectedNode ? (selectedNode.id === LEAD_ID ? t('bubbles.lead') : stage.nodes[agentFilter]?.role || agentFilter) : ''
  // stopAgent stops one node of the running turn (#255): a worker alone,
  // or the lead, which is the whole turn. The stage then updates from the
  // journal's agent events. A finished turn has nothing to stop.
  const liveConvId = conv.conversationId
  const liveTurnId = shown?.isLive ? shownTurnId : ''
  const stopAgent = useCallback(async (id) => {
    try {
      if (id === LEAD_ID) await api.stopChatTurn(liveConvId, liveTurnId)
      else await api.stopChatAgent(liveConvId, liveTurnId, id)
    } catch (err) {
      notify('chat', t('bubbles.couldNotStop', { error: String(err?.message || err) }))
    }
  }, [liveConvId, liveTurnId, t])

  // A name typed at the top replaces the derived one; an empty name takes it back (a folder chat then
  // shows its folder again, any other the backend's derived title, read anew).
  const renameChat = useCallback(async (next) => {
    const stored = await chatAccessApi.rename(bubble.conversationId, next)
    if (stored) store.patchBubble(bubble.key, { title: stored })
    else {
      if (bubble.cwd) store.patchBubble(bubble.key, { title: '' })
      verify.refresh()
    }
  }, [bubble.conversationId, bubble.key, bubble.cwd, store, verify])

  // A lite pane is named by its session, which the person sees on the circle; a chat's own title is a redacted summary.
  const liteOrbit = lite ? orbitOf(orbitSessions, { sessionId: bubble.sessionId }) : null
  const title = (lite && liteOrbit.root?.title) || bubble.title || (bubble.cwd ? titleOf(bubble.cwd) : t('bubbles.newChat'))
  // An open-ended run has its own space: the roster of its roles takes the place of the org stage, and a role's card opens that
  // role's conversation in the chat area below it (the front desk card goes back). A role with no conversation opens its board.
  const roster = !lite && bubble.conversationId ? runRoster(orbitSessions, bubble.conversationId) : null
  const showRoster = !!roster?.boss
  const openRole = showRoster ? [roster.boss, ...roster.planners, ...roster.executors].find(c => c.id === roleId) : null
  const pickRole = c => {
    if (!c) { setRoleId(null); return }
    if (c.conversationId) setRoleId(c.id)
    else { collapse(); onNavigate?.('tasks', { sessionId: c.id }) }
  }
  const showStage = !lite && access !== 'scoped' && !confined && !showRoster
  const runtime = bubble.conversationId ? bubble.runtime : setup.runtime
  const model = bubble.model || setup.model

  return (
    <>
      <div
        className={`bubble-backdrop${closing ? ' closing' : ''}`}
        data-testid="bubble-backdrop"
        onPointerDown={e => { pressOnBackdrop.current = e.target === e.currentTarget }}
        onClick={e => {
          const collapseIt = e.target === e.currentTarget && shouldCollapseOnBackdrop({
            pressStartedOnBackdrop: pressOnBackdrop.current,
            selectionText: window.getSelection?.()?.toString() || '',
            modalOpen: isModalOpen(),
          })
          pressOnBackdrop.current = false
          if (collapseIt) collapse()
        }}
      />
      <div ref={panelRef} role="dialog" tabIndex={-1} aria-label={t('bubbles.chatLabel', { name: title })} data-testid="bubble-overlay"
        className={`bubble-overlay${closing ? ' closing' : ''}${narrow ? ' narrow' : ''}`}>
        {lite ? (
          <LitePaneHeader title={title} orbit={liteOrbit} streaming={conv.streaming}
            onStopTurn={conv.stop} onOpenAgent={c => onOpenAgent?.(bubble, c)} onChanged={onChanged}
            onBoard={root => { collapse(); onNavigate?.('tasks', { sessionId: root.id }) }} onClose={onCloseChat} />
        ) : (
        <div style={{ position: 'relative', display: 'flex', alignItems: 'center', gap: 8, padding: '9px 12px', borderBottom: '1px solid var(--border)', flexShrink: 0 }}>
          {/* Title and chips wrap among themselves on a narrow pane; the buttons stay on the right. */}
          <div style={{ flex: '1 1 0', minWidth: 0, display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
            {/* The folder row below carries the badge once there is a folder. */}
            {!bubble.cwd && isCoderAccess(access) && <CoderBadge />}
            <ChatTitle title={title} canEdit={!!bubble.conversationId} onSave={renameChat} />
            {(runtime || model) && (
              <span style={{ ...chip, color: 'var(--cyan)', borderColor: 'var(--border-bright)', overflow: 'hidden', textOverflow: 'ellipsis', maxWidth: '100%' }}>
                {[runtime && runtimeLabel(runtime), model].filter(Boolean).join(' · ')}
              </span>
            )}
            <ChatModeChip state={chatMode.state} />
            {confined ? (
              <span data-testid="chip-confined" title={t('bubbles.pane.confinedWhy')} style={chip}>{t('bubbles.pane.confinedChip')}</span>
            ) : isAccess(access) ? (
              <span data-testid="chip-access" title={t(`bubbles.pane.allows.${access}`)} style={chip}>{t('bubbles.pane.accessChip', { level: t(`bubbles.pane.level.${access}`) })}</span>
            ) : bubble.conversationId && (
              <span data-testid="chip-access" title={t('bubbles.pane.accessUnknownWhy')} style={chip}>{t('bubbles.pane.accessChip', { level: t('bubbles.pane.accessUnknown') })}</span>
            )}
          </div>
          <div style={{ display: 'flex', alignItems: 'center', gap: 4, flexShrink: 0 }}>
            {showStage && (
              <button type="button" className="btn btn-ghost btn-sm" onClick={() => setStageCollapsed(c => !c)}
                aria-expanded={!stageCollapsed} title={stageCollapsed ? t('bubbles.showOrg') : t('bubbles.hideOrg')} style={{ gap: 4, fontSize: 10 }}>
                {stageCollapsed ? <ChevronDown size={12} /> : <ChevronUp size={12} />} {t('bubbles.org')}
              </button>
            )}
            {bubble.conversationId && <SettingsButton buttonRef={settingsBtn} open={settingsOpen} onToggle={() => setSettingsOpen(o => !o)} />}
            <button type="button" className="btn btn-ghost btn-sm" onClick={collapse} title={t('bubbles.collapse')} aria-label={t('bubbles.collapse')} style={{ padding: '3px 6px' }}>
              <Minimize2 size={13} />
            </button>
            <button type="button" className="btn btn-ghost btn-sm" onClick={onCloseChat} title={t('bubbles.closeChat')} aria-label={t('bubbles.closeChat')} style={{ padding: '3px 6px' }}>
              <X size={13} />
            </button>
          </div>
          {settingsOpen && bubble.conversationId && (
            <PaneSettings bubble={bubble} access={access} store={store} confined={confined} onNavigate={page => { collapse(); onNavigate?.(page) }} onClose={closeSettings} />
          )}
        </div>
        )}
        {!lite && (bubble.cwd || chatMode.state || chatMode.error) && <CoderHeader cwd={bubble.cwd} chatMode={chatMode} desktop={desktop} openEnded={{ runExists, unboundWarning: unbound.warning, unboundUnknown: unbound.unknown, conversationId: bubble.conversationId, onStopped: onRunStopped, onShowBoss: { navigate: onNavigate, before: collapse, show: !!activeBoss(orbitSessions) || !!openRun } }} />}
        {!lite && bubble.cwd && <FolderSetupNotice cwd={bubble.cwd} conversationId={bubble.conversationId || ''} />}
        {openRun?.firstTurnFailed && <OpenRunNotice reason={openRun.reason} onDismiss={() => setOpenRun(null)} navigate={onNavigate} beforeShowBoss={collapse} />}
        {!lite && view.task && <TaskHeaderCard key={view.task.taskId} task={view.task} onNavigate={onNavigate} />}
        {!lite && <ChatResetBar onClear={startFresh} onCompact={compact}
          clearDisabled={conv.streaming || (!conv.conversationId && conv.messages.length === 0)}
          compactDisabled={conv.streaming || !conv.conversationId} />}
        {showRoster && <RunRoster roster={roster} activeId={openRole ? openRole.id : null} onSelect={pickRole} deskTitle={title} />}
        <div ref={bodyRef} style={{ flex: 1, minHeight: 0, display: 'flex', flexDirection: 'column', position: 'relative' }}>
          {showStage && !stageCollapsed && (
            <>
              <div style={{ height: `${Math.round(stageRatio * 100)}%`, flexShrink: 0 }}>
                <OrgStage stage={stage} turnId={shown?.turnId || ''} working={conv.streaming}
                  leadInfo={{ runtime, model, effort: bubble.effort || setup.effort }}
                  leadIdle={bubble.conversationId ? t('bubbles.idle') : t('bubbles.ready')}
                  selectedId={selectedAgent} onSelect={selectAgent} />
              </div>
              <div className="bubble-divider" role="separator" aria-orientation="horizontal" tabIndex={0}
                aria-label={t('bubbles.resizeOrg')} aria-valuenow={Math.round(stageRatio * 100)} aria-valuemin={15} aria-valuemax={70}
                onPointerDown={startDrag} onKeyDown={onDividerKey} />
            </>
          )}
          {/* The open-ended mode is started from its own form, not by a first message: the form is the entry screen. Start makes
              the chat after the yes when it does not exist yet; the CLI then makes the boss behind it. A chat that is open
              but has no message and no boss yet (an earlier start was refused) shows the form again. */}
          {openRole ? (
            <RoleChat key={openRole.conversationId} role={openRole} frontDesk={bubble.conversationId} access={access} setup={setup} runtime={runtime}
              onBack={() => setRoleId(null)} onNavigate={onNavigate} onOpenArtifact={onOpenArtifact} />
          ) : (chatMode.state?.mode === 'open' || openEntry) && !hasMessages && !openStarted && !steerChat ? (
            <>
            <FetchedAccessWarning access={bubble.conversationId ? access : getOpenChat().spec.access} />
            <OpenStartForm getChat={getOpenChat} onChat={onOpenChat} onStarted={r => { const failed = firstTurnFailedIn(r); setOpenStarted(true); setOpenRun({ firstTurnFailed: failed, watch: !failed }) }} />
            </>
          ) : (
          <CoderChatView
            conv={conv}
            isDraft={!bubble.conversationId}
            access={access}
            accessState={verify.state}
            onRetryAccess={verify.retry}
            setup={setup}
            onSetupChange={patch => setSetup(s => ({ ...s, ...(typeof patch === 'function' ? patch(s) : patch) }))}
            draft={draft}
            onDraftChange={setDraft}
            initialScrollTop={view.scrollTop}
            onScroll={top => store.setView(bubble.key, { scrollTop: top })}
            onNavigate={onNavigate}
            onOpenArtifact={onOpenArtifact}
            runtime={runtime}
            variant={lite ? 'lite' : 'full'}
            agentFilter={agentFilter}
            agentFilterTurnId={shownTurnId}
            agentFilterName={filterName}
            onClearAgentFilter={() => setSelectedAgent(null)}
            steerChat={steerChat}
            directBoss={!!bossPane}
          />
          )}
          {selectedNode && (
            <StageDrawer node={selectedNode} calls={shown?.state?.agentCalls} leadInfo={{ runtime, model, effort: bubble.effort || setup.effort }}
              turnId={shown?.turnId || ''} isLive={!!shown?.isLive} onClose={() => setSelectedAgent(null)}
              onStop={liveConvId && liveTurnId ? stopAgent : undefined} onNavigate={onNavigate} />
          )}
        </div>
      </div>
    </>
  )
}
