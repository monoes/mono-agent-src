import { describe, it, expect } from 'vitest'
import { emptySummary, applyChatEvent, totalCost } from './coderBubbles.js'

// claude reports a resumed session's cost as a running total for the whole session (#1744). The bubble charges each
// turn what it added over the previous turn of the same session, by the rule internal/coderspend/resumed.go applies.

const ev = (type, turnId, payload = {}) => ({ type, turnId, payload, at: '2026-12-03T10:00:00Z', conversationId: 'c1' })
const models = n => ({ 'claude-haiku-5-5': { input: n, output: n, cacheRead: n, cacheCreation: n } })

// claudeTurn folds the events one claude turn journals: its session, its result snapshot and its token counters.
function claudeTurn(s, turnId, { session = 's1', runtime = 'claude', cost, tokens, costWhole, followUp, worker }) {
  s = applyChatEvent(s, ev('turn.started', turnId), false)
  if (session) s = applyChatEvent(s, ev('session.bound', turnId, { runtime, sessionId: session }), false)
  if (cost != null) s = applyChatEvent(s, ev('usage.updated', turnId, { costUsd: cost / 2, source: 'assistant' }), false)
  if (worker != null) s = applyChatEvent(s, ev('usage.updated', turnId, { agentId: 'w1', costUsd: worker }), false)
  if (cost != null) {
    s = applyChatEvent(s, ev('usage.updated', turnId, { costUsd: cost, source: 'result', ...(costWhole ? { costWhole: true } : {}) }), false)
  }
  if (tokens != null) s = applyChatEvent(s, ev('notice', turnId, { code: 'coder.usage', coderUsage: { models: models(tokens) } }), false)
  if (followUp) s = applyChatEvent(s, ev('usage.updated', turnId, { costUsd: followUp.total, source: 'result', followUp: followUp.report }), false)
  return applyChatEvent(s, ev('turn.finished', turnId, { status: 'completed' }), false)
}

function run(turns) {
  return turns.reduce((s, [id, t]) => claudeTurn(s, id, t), emptySummary())
}

describe('totalCost of resumed claude turns (#1744)', () => {
  it('counts a session\'s running totals once: 0.057, 0.203, 0.219 is 0.219', () => {
    const s = run([['t1', { cost: 0.057, tokens: 100 }], ['t2', { cost: 0.203, tokens: 200 }], ['t3', { cost: 0.219, tokens: 300 }]])
    expect(totalCost(s)).toBeCloseTo(0.219, 9)
  })

  it('takes the delta only where the same session evidently continues', () => {
    const s = run([
      ['t1', { session: 's1', cost: 0.5, tokens: 500 }],
      ['t2', { session: 's2', cost: 0.3, tokens: 300 }], // another session: whole
      ['t3', { session: 's1', cost: 0.7, tokens: 700 }], // s1 again: +0.2
      ['t4', { session: 's1', cost: 0.1, tokens: 100 }], // fell: not a running total, whole
      ['t5', { session: '', cost: 0.4, tokens: 900 }], // bound no session: whole
    ])
    expect(totalCost(s)).toBeCloseTo(0.5 + 0.3 + 0.2 + 0.1 + 0.4, 9)
  })

  it('charges a turn whole when its token counters fell or are missing', () => {
    const fell = run([['t1', { cost: 0.2, tokens: 500 }], ['t2', { cost: 0.3, tokens: 100 }]])
    expect(totalCost(fell)).toBeCloseTo(0.5, 9)
    const missing = run([['t1', { cost: 0.2 }], ['t2', { cost: 0.3, tokens: 100 }]])
    expect(totalCost(missing)).toBeCloseTo(0.5, 9)
  })

  it('charges a costWhole turn as reported and leaves no total to compare the next turn with', () => {
    const s = run([
      ['t1', { cost: 0.2, tokens: 100 }],
      ['t2', { cost: 0.05, tokens: 200, costWhole: true }], // the turn's own figure (monomind's per-turn cost)
      ['t3', { cost: 0.35, tokens: 300 }], // nothing to subtract: whole
    ])
    expect(totalCost(s)).toBeCloseTo(0.2 + 0.05 + 0.35, 9)
  })

  it('leaves other runtimes, and workers, as they were', () => {
    const codex = run([['t1', { runtime: 'codex', cost: 0.2, tokens: 100 }], ['t2', { runtime: 'codex', cost: 0.3, tokens: 200 }]])
    expect(totalCost(codex)).toBeCloseTo(0.5, 9)
    const workers = run([['t1', { cost: 0.2, tokens: 100, worker: 0.04 }], ['t2', { cost: 0.25, tokens: 200, worker: 0.03 }]])
    expect(totalCost(workers)).toBeCloseTo(0.25 + 0.04 + 0.03, 9)
  })

  it('compares the next turn with what a follow-up (the compaction) left the session at', () => {
    const s = run([
      // t1 ran to 0.2, then its compaction reported the session at 0.26: the turn's total is 0.26.
      ['t1', { cost: 0.2, tokens: 100, followUp: { total: 0.26, report: { sessionId: 's1', costUsd: 0.26, models: models(150) } } }],
      ['t2', { cost: 0.3, tokens: 200 }], // +0.04 over the compaction's report
    ])
    expect(totalCost(s)).toBeCloseTo(0.3, 9)
  })
})
