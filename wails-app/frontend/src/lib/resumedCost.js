// What a resumed claude turn added (#1744). claude reports a resumed session's cost as a running total for the whole
// session, so a bubble that summed each turn's figure counted the earlier turns again. This is the rule
// internal/coderspend/resumed.go applies to the conversation's spend (Added, turnReports.charge,
// deltaOfResumedSessions): keep the two in step.

const CUMULATIVE_RUNTIME = 'claude'

const validCost = c => typeof c === 'number' && Number.isFinite(c) && c >= 0

// sums adds the token counters over the models, or null when there is nothing to compare: no model, a counter left
// out or negative, or nothing but zeros.
function sums(models) {
  const s = [0, 0, 0, 0]
  for (const m of Object.values(models || {})) {
    const counters = [m?.input ?? 0, m?.output ?? 0, m?.cacheRead ?? 0, m?.cacheCreation ?? 0]
    if (m?.partial || counters.some(n => typeof n !== 'number' || n < 0)) return null
    counters.forEach((n, i) => { s[i] += n })
  }
  return s.some(n => n !== 0) ? s : null
}

// added is what the session spent between prev, its last report, and now: the difference only when the cost and every
// counter are at least prev's; anything else is charged whole (a doubt charges more).
function added(prev, now) {
  const a = sums(prev.models)
  const b = sums(now.models)
  if (!a || !b || now.cost < prev.cost || b.some((n, i) => n < a[i])) return now.cost
  return now.cost - prev.cost
}

// stableJSON compares two model maps whatever their key order.
const stableJSON = m => JSON.stringify(Object.keys(m).sort().map(k => [k, m[k]]))

// noteResumed folds one chat event into reports (turn -> what its lead reported about its claude session) and returns
// the new reports, or reports itself when the event says nothing about them. Turns are numbered as first seen.
export function noteResumed(reports, ev) {
  const p = ev?.payload || {}
  const turn = ev?.turnId
  if (!turn) return reports
  const all = reports || {}
  const r = all[turn] || { order: Object.keys(all).length, session: '', own: null, result: [], models: null, mixed: false, follow: null, perTurn: false }
  let next
  switch (ev.type) {
    case 'session.bound':
      if (r.session || p.runtime !== CUMULATIVE_RUNTIME || !p.sessionId) return reports
      next = { ...r, session: p.sessionId }
      break
    case 'notice': {
      const m = p.code === 'coder.usage' ? p.coderUsage?.models : null
      if (!m || Object.keys(m).length === 0) return reports
      next = { ...r, models: m, mixed: r.mixed || (r.models != null && stableJSON(r.models) !== stableJSON(m)) }
      break
    }
    case 'usage.updated':
      if (p.agentId || !validCost(p.costUsd)) return reports
      next = { ...r, perTurn: r.perTurn || !!p.costWhole }
      if (p.followUp && validCost(p.followUp.costUsd)) {
        next.follow = p.followUp
      } else {
        if (next.own == null || p.costUsd > next.own) next.own = p.costUsd
        if (p.source === 'result') next.result = [...r.result, p.costUsd]
      }
      break
    default:
      return reports
  }
  return { ...all, [turn]: next }
}

// charge is what the turn added over prev, the previous report of its session (null: none), and the report the next
// turn is compared with.
function charge(r, prev) {
  let usd = 0
  let end = prev
  if (r.own != null) {
    const now = { cost: r.own, models: r.mixed ? null : r.models }
    usd = prev ? added(prev, now) : now.cost
    // Two result figures and no follow-up's report: what the session ended at is unknown.
    if (!r.follow && r.result.some(c => c !== r.result[0])) now.models = null
    end = now
  }
  const f = r.follow
  if (f) {
    const now = { cost: f.costUsd, models: f.models || null }
    if (f.sessionId !== r.session) {
      usd += now.cost
    } else {
      usd += end ? added(end, now) : now.cost
      end = now
    }
  }
  return { usd, end }
}

// leadCharges returns costByTurn with each claude turn's figure replaced by what it added over the previous turn of the
// same session. A turn that bound no session, the first of a session, one after a turn that reported no cost and one
// marked costWhole are charged as reported; a costWhole turn leaves no total to compare a later one with.
export function leadCharges(costByTurn, reports) {
  const turns = Object.keys(reports || {}).filter(t => reports[t].session).sort((a, b) => reports[a].order - reports[b].order)
  if (turns.length === 0) return costByTurn
  const out = { ...costByTurn }
  const last = {} // session -> its latest report
  for (const turn of turns) {
    const r = reports[turn]
    if (out[turn] == null || r.perTurn) {
      delete last[r.session]
      continue
    }
    const { usd, end } = charge(r, last[r.session] || null)
    out[turn] = usd
    last[r.session] = end
  }
  return out
}
