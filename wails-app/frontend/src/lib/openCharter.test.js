import { describe, it, expect } from 'vitest'
import { LINES, EVERYTHING_LINES, DEFAULT_LINES, LIMIT_PRESETS, emptyForm, modelChoices, catalogChoices, defaultPins, JUDGING_POLICIES, PER_ASK_CHOICES, budgetChoice, buildCharter, effectiveCapUsd, usdToMicro } from './openCharter.js'

const pin = (provider, model, version) => ({ provider, model, version })
const good = (over = {}) => ({
  ...emptyForm(),
  goal: 'ship it',
  criteria: [{ kind: 'command', command: 'go test ./...', expected: 'ok' }],
  budget: { choice: 'fixed', usd: '5' },
  pins: { boss: pin('anthropic', 'opus', '4'), verifier: pin('anthropic', 'sonnet', '4'), judging: 'default' },
  ...over,
})

describe('the seven lifted lines', () => {
  it('are the charter\'s names in its order, "everything" excludes platform caps, and defaults exclude destructive_local too', () => {
    expect(LINES).toEqual(['spending', 'destructive_local', 'secrets_vault', 'outbound_third_party', 'install_software', 'host_settings', 'platform_caps'])
    expect(EVERYTHING_LINES).toEqual(LINES.slice(0, 6))
    expect(DEFAULT_LINES).toEqual(['spending', 'secrets_vault', 'outbound_third_party', 'install_software', 'host_settings'])
    expect(emptyForm().lines).toEqual(DEFAULT_LINES)
  })
})

describe('the budget defaults to unlimited and still validates explicit choices', () => {
  it('defaults to unlimited, and still refuses an empty choice if cleared', () => {
    expect(emptyForm().budget).toEqual({ choice: 'unlimited', usd: '' })
    const r = buildCharter(good({ budget: { choice: '', usd: '' } }))
    expect(r.charter).toBeNull()
    expect(r.errors.budget).toBeTruthy()
  })
  it('unlimited is no_ceiling for the charter and no cap for the task session', () => {
    expect(budgetChoice('unlimited', '')).toEqual({ limits: { no_ceiling: true }, sessionBudgetUsd: null })
    const r = buildCharter(good({ budget: { choice: 'unlimited', usd: '' } }))
    expect(r.charter.limits.no_ceiling).toBe(true)
    expect(r.charter.limits.budget_micro).toBeUndefined()
  })
  it('a fixed amount is budget_micro for the charter and the same dollars for the task session', () => {
    expect(budgetChoice('fixed', '12.5')).toEqual({ limits: { budget_micro: 12500000 }, sessionBudgetUsd: 12.5 })
    expect(buildCharter(good()).charter.limits.budget_micro).toBe(5000000)
  })
  it('refuses a fixed amount that is empty, zero, negative or not a number', () => {
    for (const usd of ['', '0', '-1', 'abc', '1e400']) expect(budgetChoice('fixed', usd).error, usd).toBeTruthy()
  })
  it('the effective cap is the smaller of the two, and unlimited on both is no cap', () => {
    expect(effectiveCapUsd(5, 3)).toBe(3)
    expect(effectiveCapUsd(null, 3)).toBe(3)
    expect(effectiveCapUsd(5, null)).toBe(5)
    expect(effectiveCapUsd(null, null)).toBeNull()
  })
  it('converts dollars to micro-dollars without float drift', () => {
    expect(usdToMicro('0.1')).toBe(100000)
    expect(usdToMicro('19.99')).toBe(19990000)
    expect(usdToMicro('0.0000001')).toBeNaN() // finer than a micro-dollar is refused, not rounded
  })
})

describe('buildCharter', () => {
  it('builds the charter file the CLI reads, with the defaults of the standard preset', () => {
    const { charter, errors } = buildCharter(good({ lines: ['spending'], perAsk: { ...emptyForm().perAsk, enabled: false } }))
    expect(errors).toEqual({})
    expect(charter).toEqual({
      goal: 'ship it',
      criteria: [{ kind: 'command', command: 'go test ./...', expected: 'ok' }],
      limits: { tree_depth: 4, live_per_tree: 12, max_concurrent: 12, spawn_rate: 6, open_sessions: 50, max_total: 100, budget_micro: 5000000 },
      lines: ['spending'],
      pins: { boss: pin('anthropic', 'opus', '4'), verifier: pin('anthropic', 'sonnet', '4'), judging_policy: 'default' },
      per_ask: {},
    })
    expect(LIMIT_PRESETS.standard).toEqual({ tree_depth: 4, live_per_tree: 12, max_concurrent: 12, spawn_rate: 6, open_sessions: 50, max_total: 100 })
  })
  it('needs a goal and pins that differ; criteria are optional but any added criterion must be complete', () => {
    expect(buildCharter(good({ goal: '  ' })).errors.goal).toBeTruthy()
    const emptyCrit = buildCharter(good({ criteria: [] }))
    expect(emptyCrit.errors).toEqual({})
    expect(emptyCrit.charter.criteria).toEqual([])
    expect(buildCharter(good({ criteria: [{ kind: 'rubric', text: '' }] })).errors.criteria).toBeTruthy()
    expect(buildCharter(good({ criteria: [{ kind: 'command', command: 'npm test', expected: '' }] })).errors.criteria).toBeTruthy()
    expect(buildCharter(good({ criteria: [{ kind: 'rubric', text: 'reads well' }] })).charter.criteria).toEqual([{ kind: 'rubric', text: 'reads well' }])
    const same = pin('a', 'm', '1')
    expect(buildCharter(good({ pins: { boss: same, verifier: { ...same }, judging: 'j' } })).errors.verifier).toBeTruthy()
    expect(buildCharter(good({ pins: { boss: pin('', '', ''), verifier: same, judging: 'j' } })).errors.boss).toBeTruthy()
    expect(buildCharter(good({ pins: { boss: same, verifier: pin('a', 'n', '1'), judging: '' } })).errors.judging).toBeTruthy()
  })
  it('lines are only what is ticked, by name, and an unknown name is refused', () => {
    expect(buildCharter(good({ lines: [] })).charter.lines).toEqual([])
    expect(buildCharter(good({ lines: ['host_settings', 'spending'] })).charter.lines).toEqual(['spending', 'host_settings'])
    expect(buildCharter(good({ lines: ['everything'] })).errors.lines).toBeTruthy()
  })
  it('per-ask limits are omitted (deny) when switched off, and when on need every number, a bounded access and run caps', () => {
    expect(buildCharter(good({ perAsk: { ...emptyForm().perAsk, enabled: false } })).charter.per_ask).toEqual({})
    const on = { enabled: true, spendUsd: '1', tasks: '2', access: 'coding', depth: '1', runSpendUsd: '5', runTasks: '10' }
    expect(buildCharter(good({ perAsk: on })).charter.per_ask).toEqual({ ask_spend_micro: 1000000, ask_tasks: 2, ask_access: 'coding', ask_depth: 1, run_spend_micro: 5000000, run_tasks: 10 })
    expect(buildCharter(good({ perAsk: { ...on, access: 'full' } })).errors.perAsk).toBeTruthy()
    expect(buildCharter(good({ perAsk: { ...on, runSpendUsd: '0.5' } })).errors.perAsk).toBeTruthy()
    expect(buildCharter(good({ perAsk: { ...on, runTasks: '1' } })).errors.perAsk).toBeTruthy()
    expect(buildCharter(good({ perAsk: { ...on, tasks: '' } })).errors.perAsk).toBeTruthy()
  })
  it('max concurrent above live per tree is refused, not chosen for the person', () => {
    const limits = { ...LIMIT_PRESETS.standard, max_concurrent: 31 }
    expect(buildCharter(good({ limits })).errors.limits).toBeTruthy()
  })
})

describe('the form refuses what charter.go refuses, so Review does not fail with a CLI-only message', () => {
  const lim = over => buildCharter(good({ limits: { ...LIMIT_PRESETS.standard, ...over } })).errors.limits
  it('tree depth is 1 to 12', () => {
    expect(lim({ tree_depth: 13 })).toBeTruthy()
    expect(lim({ tree_depth: 0 })).toBeTruthy()
    expect(lim({ tree_depth: 12 })).toBeFalsy()
  })
  it('max total is not below live per tree', () => {
    expect(lim({ live_per_tree: 12, max_total: 11 })).toBeTruthy()
    expect(lim({ live_per_tree: 12, max_total: 12 })).toBeFalsy()
  })
  it('live per tree is at most the host\'s own limit of 12 live sessions (#1815)', () => {
    expect(lim({ live_per_tree: 13 })).toBeTruthy()
    expect(lim({ live_per_tree: 12 })).toBeFalsy()
  })
  it('numbers beyond a safe integer or a sane size are refused, not rounded', () => {
    expect(lim({ open_sessions: '9007199254740993' })).toBeTruthy()
    expect(lim({ open_sessions: '99999999' })).toBeTruthy()
    const on = { enabled: true, spendUsd: '1', tasks: '99999999999999999999', access: 'coding', depth: '1', runSpendUsd: '5', runTasks: '99999999999999999999' }
    expect(buildCharter(good({ perAsk: on })).errors.perAsk).toBeTruthy()
  })
})

describe('free text is held to what the CLI will take for an app start', () => {
  it('refuses a goal or a criterion over 2000 characters', () => {
    expect(buildCharter(good({ goal: 'é'.repeat(2001) })).errors.text).toBeTruthy()
    expect(buildCharter(good({ goal: 'é'.repeat(2000) })).errors.text).toBeFalsy()
    expect(buildCharter(good({ criteria: [{ kind: 'rubric', text: 'x'.repeat(2001) }] })).errors.text).toBeTruthy()
  })
  it('refuses zero-width, bidi, tag, variation-selector, separator and control characters, but keeps newline and tab', () => {
    for (const bad of ['a\u200bb', 'a\u202eb', 'a\u{E0041}', 'a\ufe0f', 'a\u2028b', 'a\u0000b', 'a\ue000', 'a\u00a0b', 'a\u3000b', 'a\u2800b', 'a\u3164b', 'a\u034fb', 'a\u180bb', 'a\u17b4b']) {
      expect(buildCharter(good({ goal: bad })).errors.text, JSON.stringify(bad)).toBeTruthy()
    }
    expect(buildCharter(good({ goal: 'line one\n\tline two' })).errors.text).toBeFalsy()
    expect(buildCharter(good({ pins: { boss: pin('anthropic', 'op\u200bus', '4'), verifier: pin('a', 's', '4'), judging: 'j' } })).errors.text).toBeTruthy()
    expect(buildCharter(good({ pins: { boss: pin('anthropic', 'opus', '4'), verifier: pin('a', 's', '4'), judging: 'j\u202e' } })).errors.text).toBeTruthy()
  })
})

const ROSTER = { runtimes: [
  { runtime: 'claude', installed: true, version: '2.1', models: [{ model: 'opus', state: 'stale' }, { model: 'sonnet', state: 'ready' }, { model: 'haiku', state: 'failed' }] },
  { runtime: 'codex', installed: true, version: '0.9', models: [{ model: 'gpt', state: 'ready' }] },
  { runtime: 'gone', installed: false, version: '1', models: [{ model: 'x', state: 'ready' }] },
] }

describe('the defaults of the start form', () => {
  it('start with the per-ask limits switched on, so the boss approves small plans and budget requests (#1814)', () => {
    const r = buildCharter(good())
    expect(emptyForm().perAsk.enabled).toBe(true)
    expect(r.errors).toEqual({})
    expect(r.charter.per_ask.ask_tasks).toBeGreaterThan(0)
    expect(r.charter.per_ask.ask_spend_micro).toBeGreaterThan(0)
  })
  it('start with unlimited budget, default lines without destructive_local, judging policy, and per-ask limits, needing only goal and pins', () => {
    const f = emptyForm()
    expect(JUDGING_POLICIES).toContain(f.pins.judging)
    for (const k of Object.keys(PER_ASK_CHOICES)) expect(PER_ASK_CHOICES[k]).toContain(f.perAsk[k])
    const pins = { boss: pin('claude', 'sonnet', '2.1'), verifier: pin('codex', 'gpt', '0.9'), judging: f.pins.judging }
    const r = buildCharter({ ...f, goal: 'g', pins })
    expect(r.errors).toEqual({})
    expect(r.charter.criteria).toEqual([])
    expect(r.charter.limits.no_ceiling).toBe(true)
    expect(r.charter.lines).toEqual(DEFAULT_LINES)
    expect(r.charter.per_ask.run_tasks).toBeGreaterThanOrEqual(r.charter.per_ask.ask_tasks)
  })
  it('keep the per-ask run caps at least as large as the per-ask limits in every choice', () => {
    expect(Math.min(...PER_ASK_CHOICES.runSpendUsd.map(Number))).toBeGreaterThanOrEqual(Math.min(...PER_ASK_CHOICES.spendUsd.map(Number)))
  })
})

describe('the model choices of the roster', () => {
  it('list the models that did not fail on installed runtimes, ready ones first, a runtime being the provider', () => {
    expect(modelChoices(ROSTER)).toEqual([
      { provider: 'claude', model: 'sonnet', version: '2.1', ready: true },
      { provider: 'codex', model: 'gpt', version: '0.9', ready: true },
      { provider: 'claude', model: 'opus', version: '2.1', ready: false },
    ])
  })
  it('are empty for a roster that is missing, an error, or has nothing usable', () => {
    for (const r of [undefined, null, { error: 'x' }, { runtimes: [] }, { runtimes: [{ runtime: 'a', models: [{ model: 'm', state: 'failed' }] }] }]) expect(modelChoices(r)).toEqual([])
  })
  it('give a boss and a different verifier, or an empty verifier when there is one model', () => {
    const d = defaultPins(modelChoices(ROSTER))
    expect(d.boss).toEqual(pin('claude', 'sonnet', '2.1'))
    expect(d.verifier).toEqual(pin('codex', 'gpt', '0.9'))
    expect(defaultPins([{ provider: 'a', model: 'm', version: '1', ready: true }]).verifier).toEqual(pin('', '', ''))
    expect(defaultPins([])).toEqual({ boss: pin('', '', ''), verifier: pin('', '', '') })
  })
  it('lead with the strongest ready model, never the small one that happens to be listed first', () => {
    const listed = ['claude-haiku-5-5', 'claude-sonnet-5-5', 'claude-opus-5-5'].map(model => ({ provider: 'claude', model, version: '2', ready: true }))
    const d = defaultPins(listed)
    expect([d.boss.model, d.verifier.model]).toEqual(['claude-opus-5-5', 'claude-sonnet-5-5'])
  })
  it('never verify the boss with another name of its own model', () => {
    const listed = ['opus', 'claude-opus-5-5', 'haiku'].map(model => ({ provider: 'claude', model, version: '2', ready: true }))
    const d = defaultPins(listed)
    expect([d.boss.model, d.verifier.model]).toEqual(['opus', 'haiku'])
  })
})

describe('catalogChoices', () => {
  it('lists every model of every runtime, none marked ready, and tolerates junk', () => {
    expect(catalogChoices([{ provider: 'claude', version: '2', models: ['a', 'b'] }, { provider: 'x', models: [] }, null])).toEqual([
      { provider: 'claude', model: 'a', version: '2', ready: false }, { provider: 'claude', model: 'b', version: '2', ready: false }])
    expect(catalogChoices(undefined)).toEqual([])
  })
})
