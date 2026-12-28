// The at-a-glance home. Every number comes from the CLI — `summary`,
// `org summary`, `workflow list` and `workflow executions --all` (see
// dashboard/useDashboardData.js); this page only lays the cards out.
import { useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { RefreshCw, GitBranch } from 'lucide-react'
import { api, reportRunFailure } from '../services/api.js'
import { GetVersion } from '../wailsjs/go/main/App'
import { getHealth, subscribeHealth, summarize } from '../lib/health.js'
import { useDashboardData } from './dashboard/useDashboardData.js'
import { attentionItems, unreadSections } from './dashboard/attention.js'
import AttentionStrip from './dashboard/AttentionStrip.jsx'
import StatRow from './dashboard/StatRow.jsx'
import WorkflowsCard from './dashboard/WorkflowsCard.jsx'
import RecentRunsCard from './dashboard/RecentRunsCard.jsx'
import ActivityCard from './dashboard/ActivityCard.jsx'
import SystemCard from './dashboard/SystemCard.jsx'
import OrgsCard from './dashboard/OrgsCard.jsx'
import AutomationsCard from './dashboard/AutomationsCard.jsx'
import AccountsCard from './dashboard/AccountsCard.jsx'
import { loadScope, saveScope, currentProfileId } from './dashboard/scope.js'
import ProfilesCard from './dashboard/ProfilesCard.jsx'
import FinishSetupCard from './dashboard/FinishSetupCard.jsx'
import { bridgeState, clearDismissed, loadDismissed, saveDismissed } from './dashboard/getStarted.js'
import NewProfileModal from '../components/NewProfileModal.jsx'
import { switchToProfile } from './dashboard/profileSwitch.js'
import i18nOr from '../lib/i18nOr.js'

export default function Dashboard({ isActive = true, onRefresh, onNavigate, onOpenHil }) {
  const { t } = useTranslation()
  const [scope, setScopeState] = useState(loadScope)
  const setScope = (s) => { saveScope(s); setScopeState(s) }
  const { summary, summaryFailed, noProfile, extension, orgs, workflows, executions, loading, refresh, setExecutions, reloadLists } = useDashboardData({ active: isActive, scope })
  const bridge = bridgeState(summary?.services?.bridge, extension)
  const [setupHidden, setSetupHidden] = useState(loadDismissed)
  // Help can un-hide the setup card while this page is in the background.
  useEffect(() => { if (isActive) setSetupHidden(loadDismissed()) }, [isActive])
  const currentId = currentProfileId(summary)
  const [ver, setVer] = useState(null)
  const [newProfileOpen, setNewProfileOpen] = useState(false)
  const [refreshing, setRefreshing] = useState(false)
  const [health, setHealth] = useState(getHealth())
  useEffect(() => {
    let alive = true
    GetVersion().then(v => { if (alive) setVer(v) }).catch(() => {})
    return () => { alive = false }
  }, [])
  useEffect(() => subscribeHealth(setHealth), [])
  const items = useMemo(
    () => attentionItems(summary, orgs, health?.report ? summarize(health.report) : null),
    [summary, orgs, health],
  )

  // Timers started here must not outlive the page (it can be hidden mid-run).
  const timers = useRef(new Set())
  useEffect(() => () => { timers.current.forEach(clearTimeout); timers.current.clear() }, [])
  const later = (fn, ms) => {
    const id = setTimeout(() => { timers.current.delete(id); fn() }, ms)
    timers.current.add(id)
  }
  const handleRefresh = async () => {
    setRefreshing(true)
    try {
      await Promise.all([onRefresh?.(), refresh()])
    } finally {
      later(() => setRefreshing(false), 400)
    }
  }
  // Optimistic status flips so the row reacts at once; the next poll corrects it.
  const handleRun = async (id) => {
    setExecutions(prev => prev.map(e => (e.workflow_id === id && e.status !== 'RUNNING' ? { ...e, status: 'RUNNING' } : e)))
    const started = await api.runWorkflow(id)
    if (!started?.ok) {
      reloadLists() // undo the optimistic RUNNING at once
      reportRunFailure(started?.error || i18nOr('ui6PagesMisc.run_failed'), {
        activateAndRun: async () => { await handleToggle(id, true); await handleRun(id) },
      })
      return
    }
    later(reloadLists, 1500)
  }
  const handleStop = async (executionId) => {
    setExecutions(prev => prev.map(e => (e.id === executionId ? { ...e, status: 'CANCELLED' } : e)))
    await api.cancelWorkflow(executionId)
    later(reloadLists, 500)
  }
  const handleToggle = async (id, active) => {
    await api.setWorkflowActive(id, active)
    await reloadLists()
  }

  const versionTag = ver ? ` · v${ver.version.replace(/^v/, '')}` : ''

  return (
    <>
      <div className="page-header">
        <div className="page-header-left">
          <div className="page-title">{t('dashboard.title')}</div>
          <div className="page-subtitle" title={`${t('dashboard.subtitle')}${versionTag}`}>{t('dashboard.subtitle')}{versionTag}</div>
        </div>
        <div className="page-header-right">
          <div className="dash-scope" role="group" aria-label={t('dashboard.scope.label')}>
            <button className={`btn btn-sm ${scope === 'profile' ? 'btn-secondary' : 'btn-ghost'}`}
              aria-pressed={scope === 'profile'} onClick={() => setScope('profile')}>
              {t('dashboard.scope.profile')}
            </button>
            <button className={`btn btn-sm ${scope === 'global' ? 'btn-secondary' : 'btn-ghost'}`}
              aria-pressed={scope === 'global'} onClick={() => setScope('global')}>
              {t('dashboard.scope.global')}
            </button>
          </div>
          {setupHidden && !loading && (
            <button className="btn btn-ghost btn-sm" onClick={() => { clearDismissed(); setSetupHidden(false) }}>
              {t('getStartedReopen.showAgain')}
            </button>
          )}
          <button className="btn btn-ghost btn-sm" onClick={handleRefresh} style={{ gap: 5 }}>
            <RefreshCw size={13} style={{ animation: refreshing ? 'spin 0.7s linear infinite' : 'none' }} />
            {t('dashboard.refresh')}
          </button>
          <button className="btn btn-secondary btn-sm" onClick={() => onNavigate('noderunner')} style={{ gap: 5 }}>
            <GitBranch size={13} /> {t('dashboard.workflowEditor')}
          </button>
        </div>
      </div>

      <div className="page-body dash-page">
        <FinishSetupCard isActive={isActive} hidden={setupHidden}
          onDismiss={() => { saveDismissed(); setSetupHidden(true) }} />
        {noProfile && scope === 'profile' ? (
          <div className="card dash-empty-state" data-testid="dash-no-profile">
            <div className="section-title">{t('dashboard.noProfile.title')}</div>
            <p>{t('dashboard.noProfile.body')}</p>
            <button className="btn btn-primary btn-sm" onClick={() => setNewProfileOpen(true)}>
              {t('dashboard.noProfile.action')}
            </button>
            <NewProfileModal open={newProfileOpen} onClose={() => setNewProfileOpen(false)}
              onCreated={(p) => p?.id && switchToProfile(p.id)} />
          </div>
        ) : (<>
        <AttentionStrip items={items} loading={loading} failed={summaryFailed} unread={unreadSections(summary)}
          onNavigate={onNavigate} onOpenHil={onOpenHil} onRetry={handleRefresh} />
        <StatRow summary={summary} orgs={orgs} loading={loading} onNavigate={onNavigate} />
        <div className="dashboard-grid">
          <div className="dash-col">
            <WorkflowsCard workflows={workflows} executions={executions} schedules={summary?.schedules}
              onRun={handleRun} onStop={handleStop} onToggle={handleToggle} onNavigate={onNavigate}
              currentId={currentId} />
            <RecentRunsCard executions={executions} onNavigate={onNavigate} currentId={currentId} />
            <ActivityCard summary={summary} onNavigate={onNavigate} />
          </div>
          <div className="dash-col">
            {scope === 'global' && <ProfilesCard summary={summary} />}
            <SystemCard summary={summary} bridge={bridge} onNavigate={onNavigate} />
            <OrgsCard orgs={orgs} onNavigate={onNavigate} />
            <AutomationsCard summary={summary} onNavigate={onNavigate} />
            <AccountsCard summary={summary} onNavigate={onNavigate} />
          </div>
        </div>
        </>)}
      </div>
    </>
  )
}
