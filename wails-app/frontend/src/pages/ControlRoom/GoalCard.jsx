import { useTranslation } from 'react-i18next'
import { clip, num } from './controlRoomModel.js'

// The run's goal, its criteria and the judge's reported progress (`goal` of the overview, #1834). The count is the judge's
// opinion from its latest judgment, never a finish decision; a criterion it has not reported shows "?".
export default function GoalCard({ goal }) {
  const { t } = useTranslation()
  if (!goal || typeof goal !== 'object') return null
  const criteria = Array.isArray(goal.criteria) ? goal.criteria.slice(0, 20) : []
  const progress = Array.isArray(goal.progress) ? goal.progress.slice(0, 20) : []
  return (
    <section className="cr-card" aria-label={t('controlRoom.goal.title')} data-testid="cr-goal">
      <h3>{t('controlRoom.goal.title')}</h3>
      <p data-testid="cr-goal-text">{clip(goal.text, 400)}</p>
      {criteria.length > 0 ? (
        <ul className="cr-counters">
          {criteria.map((c, i) => <li key={i}><span className="cr-mono">{clip(c?.kind, 16)}</span> {clip(c?.text, 120)}</li>)}
        </ul>
      ) : null}
      {progress.length > 0 ? (
        <>
          <p className="cr-meta">{t('controlRoom.goal.progressNote')}</p>
          <ul className="cr-counters" data-testid="cr-goal-progress">
            {progress.map((p, i) => (
              <li key={i}>{clip(p?.text, 120)}: {typeof p?.count === 'number' ? num(p.count) : '?'} / {num(p?.target)}</li>
            ))}
          </ul>
        </>
      ) : null}
    </section>
  )
}
