// @vitest-environment jsdom
// The onboarding shell: which step it opens at, the footer (Back, Skip for now,
// Continue), Enter, the rail. The steps are swapped for stubs, so these tests
// keep testing the shell when the real steps replace the placeholders.
import React from 'react'
import { describe, it, expect, vi, beforeAll, beforeEach, afterEach, afterAll } from 'vitest'
import '@testing-library/jest-dom/vitest'
import { render, screen, fireEvent, cleanup, act, within } from '@testing-library/react'
import i18n from '../i18n.js'
import Onboarding, { STEP_COMPONENTS } from './Onboarding.jsx'
import { STEPS } from './steps.js'

const IDS = ['welcome', 'system', 'profile', 'about', 'monomind', 'agents', 'browser', 'permissions', 'firstRun', 'finish']
const original = { ...STEP_COMPONENTS }
const seen = {}
const stub = { dialog: false }
beforeAll(() => {
  for (const id of IDS) {
    STEP_COMPONENTS[id] = function StubStep(props) {
      seen[id] = props
      return (
        <div data-testid={`step-${id}`}>
          <button type="button" onClick={() => props.setCanContinue(true)}>allow</button>
          <textarea aria-label="notes" />
          <input aria-label="name" type="text" />
          {stub.dialog && <div role="dialog"><input aria-label="dialog field" type="text" /></div>}
          <form onSubmit={e => e.preventDefault()}><input aria-label="form field" type="text" /></form>
        </div>
      )
    }
  }
})
afterAll(() => { Object.assign(STEP_COMPONENTS, original) })

const stateOf = (over = {}, statuses = {}) => ({
  completed: false, currentStep: 'welcome', profileId: 'p1',
  steps: IDS.map(id => ({ id, status: statuses[id] || 'todo' })), ...over,
})
let actions
beforeEach(async () => {
  await i18n.changeLanguage('en')
  actions = {
    reload: vi.fn(() => Promise.resolve({ ok: true })),
    mark: vi.fn(() => Promise.resolve({ ok: true })),
    skip: vi.fn(() => Promise.resolve({ ok: true })),
    complete: vi.fn(() => Promise.resolve({ ok: true })),
    onFinish: vi.fn(),
  }
})
afterEach(() => { cleanup(); stub.dialog = false; for (const k of Object.keys(seen)) delete seen[k] })

const show = (props = {}) => render(<Onboarding state={stateOf()} {...actions} {...props} />)
const heading = () => screen.getByRole('heading', { level: 1 })
const button = name => screen.queryByRole('button', { name })
const allow = () => fireEvent.click(screen.getByRole('button', { name: 'allow' }))
const flush = () => act(async () => { await Promise.resolve() })

describe('the onboarding shell', () => {
  it('lists the ten steps in order, with welcome, profile and finish not skippable', () => {
    expect(STEPS.map(s => s.id)).toEqual(IDS)
    expect(STEPS.filter(s => !s.skippable).map(s => s.id)).toEqual(['welcome', 'profile', 'finish'])
  })

  it('opens at the step the state names', () => {
    show({ state: stateOf({ currentStep: 'monomind' }) })
    expect(heading()).toHaveTextContent(i18n.t('onboarding.monomind.title'))
    expect(heading()).toHaveTextContent('Turn on monomind')
    expect(screen.getByTestId('step-monomind')).toBeInTheDocument()
    expect(screen.getByText('Step 5 of 10 · monomind')).toBeInTheDocument()
  })

  it('opens at startStep over the state', () => {
    show({ state: stateOf({ currentStep: 'monomind' }), startStep: 'browser' })
    expect(heading()).toHaveTextContent('Connect your browser')
  })

  it('hands every step its props', () => {
    show({ state: stateOf({ currentStep: 'about' }) })
    const p = seen.about
    expect(p.state.profileId).toBe('p1')
    expect(p.profileId).toBe('p1')
    expect(p.mode).toBe('full')
    for (const fn of ['reload', 'mark', 'skip', 'complete', 'onDone', 'onFinish', 'setCanContinue', 'setOnContinue', 'setContinueLabel', 'goTo']) {
      expect(typeof p[fn]).toBe('function')
    }
  })

  it('hides Skip on welcome, profile and finish', () => {
    for (const id of IDS) {
      const { unmount } = show({ startStep: id })
      const skippable = !['welcome', 'profile', 'finish'].includes(id)
      expect(button('Skip for now') !== null).toBe(skippable)
      unmount()
    }
  })

  it('keeps Continue disabled until the step allows it', () => {
    show({ startStep: 'system' })
    expect(button('Continue')).toBeDisabled()
    allow()
    expect(button('Continue')).toBeEnabled()
    fireEvent.click(button('Continue'))
    expect(heading()).toHaveTextContent('Create your profile')
    // the next step starts disallowed again
    expect(button('Continue')).toBeDisabled()
  })

  it('Skip calls skip(id) and moves to the next step', async () => {
    show({ startStep: 'system' })
    fireEvent.click(button('Skip for now'))
    await flush()
    expect(actions.skip).toHaveBeenCalledWith('system')
    expect(heading()).toHaveTextContent('Create your profile')
  })

  it('stays on the step and shows the error when skip fails', async () => {
    actions.skip = vi.fn(() => Promise.resolve({ ok: false, loginRequired: false, message: 'cannot write' }))
    show({ startStep: 'agents' })
    fireEvent.click(button('Skip for now'))
    await flush()
    expect(heading()).toHaveTextContent('Your agents')
    expect(screen.getByRole('alert')).toHaveTextContent('cannot write')
  })

  it('Back never goes before welcome', () => {
    show({ startStep: 'system' })
    fireEvent.click(button('Back'))
    expect(heading()).toHaveTextContent('Welcome')
    expect(button('Back')).toBeNull()
    fireEvent.keyDown(heading(), { key: 'Enter' })
    expect(heading()).toHaveTextContent('Welcome')
  })

  it('Enter continues only when Continue is enabled', () => {
    show({ startStep: 'system' })
    fireEvent.keyDown(heading(), { key: 'Enter' })
    expect(heading()).toHaveTextContent('System check')
    allow()
    fireEvent.keyDown(screen.getByLabelText('notes'), { key: 'Enter' })
    expect(heading()).toHaveTextContent('System check')
    fireEvent.keyDown(screen.getByLabelText('name'), { key: 'Enter', isComposing: true })
    expect(heading()).toHaveTextContent('System check')
    fireEvent.keyDown(screen.getByLabelText('name'), { key: 'Enter' })
    expect(heading()).toHaveTextContent('Create your profile')
  })

  it('Enter continues only from inside the panel, outside dialogs and forms, and not while held', () => {
    stub.dialog = true
    show({ startStep: 'system', banners: <input aria-label="banner field" type="text" /> })
    allow()
    for (const where of ['banner field', 'dialog field', 'form field']) {
      fireEvent.keyDown(screen.getByLabelText(where), { key: 'Enter' })
      expect(heading()).toHaveTextContent('System check')
    }
    fireEvent.keyDown(document.body, { key: 'Enter' })
    fireEvent.keyDown(screen.getByLabelText('name'), { key: 'Enter', repeat: true })
    expect(heading()).toHaveTextContent('System check')
    fireEvent.keyDown(heading(), { key: 'Enter' })
    expect(heading()).toHaveTextContent('Create your profile')
  })

  it('Enter with focus on the page itself continues, unless a dialog is open', () => {
    const { unmount } = show({ startStep: 'system' })
    fireEvent.keyDown(document.body, { key: 'Enter' })
    expect(heading()).toHaveTextContent('System check')
    allow()
    fireEvent.keyDown(document.body, { key: 'Enter' })
    expect(heading()).toHaveTextContent('Create your profile')
    unmount()
    show({ startStep: 'system', banners: <div role="dialog">sign in</div> })
    allow()
    fireEvent.keyDown(document.body, { key: 'Enter' })
    expect(heading()).toHaveTextContent('System check')
  })

  it('Enter in a single-line text input inside the step continues when Continue is enabled', () => {
    show({ startStep: 'about' })
    allow()
    fireEvent.keyDown(screen.getByLabelText('name'), { key: 'Enter' })
    expect(heading()).toHaveTextContent('Turn on monomind')
  })

  it('finishes once: a last-step handler that finishes with a nav is not followed by a second finish', async () => {
    show({ startStep: 'finish' })
    act(() => { seen.finish.setOnContinue(async () => { await Promise.resolve(); seen.finish.onDone({ page: 'orgs' }); return true }) })
    allow()
    fireEvent.click(button('Continue'))
    await flush()
    await flush()
    expect(actions.onFinish).toHaveBeenCalledTimes(1)
    expect(actions.onFinish).toHaveBeenCalledWith({ page: 'orgs' })
  })

  it('a handler that resolves to a failed callStep result stays and shows the message', async () => {
    show({ startStep: 'about' })
    act(() => { seen.about.setOnContinue(() => Promise.resolve({ ok: false, loginRequired: false, message: 'could not save' })) })
    allow()
    fireEvent.click(button('Continue'))
    await flush()
    expect(heading()).toHaveTextContent('About you')
    expect(screen.getByRole('alert')).toHaveTextContent('could not save')
  })

  it('Enter on a focused button does not also continue', () => {
    show({ startStep: 'agents' })
    allow()
    fireEvent.keyDown(button('Skip for now'), { key: 'Enter' })
    expect(heading()).toHaveTextContent('Your agents')
    expect(actions.skip).not.toHaveBeenCalled()
  })

  it('runs the step\'s onContinue first and stays when it resolves to false', async () => {
    show({ startStep: 'profile' })
    const handler = vi.fn(() => Promise.resolve(false))
    act(() => { seen.profile.setOnContinue(handler); seen.profile.setContinueLabel('Create profile') })
    allow()
    fireEvent.click(button('Create profile'))
    await flush()
    expect(handler).toHaveBeenCalledTimes(1)
    expect(heading()).toHaveTextContent('Create your profile')
    handler.mockImplementation(() => Promise.resolve(true))
    fireEvent.click(button('Create profile'))
    await flush()
    expect(heading()).toHaveTextContent('About you')
    expect(button('Continue')).toBeInTheDocument()
  })

  it('onDone advances, goTo jumps, and the last step finishes', () => {
    show({ startStep: 'firstRun' })
    act(() => seen.firstRun.goTo('agents'))
    expect(heading()).toHaveTextContent('Your agents')
    act(() => seen.agents.goTo('finish'))
    expect(heading()).toHaveTextContent("You're set")
    act(() => seen.finish.onDone({ page: 'orgs' }))
    expect(actions.onFinish).toHaveBeenCalledWith({ page: 'orgs' })
  })

  it('shows skipped steps as skipped in the rail', () => {
    const { container } = show({ state: stateOf({ currentStep: 'profile' }, { welcome: 'done', system: 'skipped' }) })
    const rail = screen.getByRole('navigation', { name: 'Setup progress' })
    expect(within(rail).getAllByRole('listitem')).toHaveLength(10)
    expect(container.querySelector('[data-step="system"]')).toHaveAttribute('data-status', 'skipped')
    expect(container.querySelector('[data-step="welcome"]')).toHaveAttribute('data-status', 'done')
    expect(container.querySelector('[data-step="profile"]')).toHaveAttribute('aria-current', 'step')
    expect(within(rail).getByRole('img', { name: 'Step 2, System check: skipped' })).toBeInTheDocument()
  })

  it('profile mode walks about, monomind and browser, all skippable, and finishes after browser', () => {
    show({ mode: 'profile', state: stateOf({ completed: true, currentStep: 'finish' }) })
    const rail = screen.getByRole('navigation', { name: 'Setup progress' })
    expect(within(rail).getAllByRole('listitem')).toHaveLength(3)
    expect(heading()).toHaveTextContent('About you')
    expect(button('Skip for now')).toBeInTheDocument()
    act(() => seen.about.goTo('browser'))
    allow()
    fireEvent.click(button('Done'))
    expect(actions.onFinish).toHaveBeenCalledWith(undefined)
    expect(actions.complete).not.toHaveBeenCalled()
  })

  it('clicking a step in the rail jumps directly to that step, forward and backward', () => {
    show({ state: stateOf({ currentStep: 'system' }, { welcome: 'done' }) })
    const rail = screen.getByRole('navigation', { name: 'Setup progress' })
    expect(heading()).toHaveTextContent('System check')
    // jump forward to Browser
    fireEvent.click(within(rail).getByRole('button', { name: /Browser/ }))
    expect(heading()).toHaveTextContent('Connect your browser')
    expect(rail.querySelector('[data-step="browser"]')).toHaveAttribute('aria-current', 'step')
    // jump backward to Welcome
    fireEvent.click(within(rail).getByRole('button', { name: /Welcome/ }))
    expect(heading()).toHaveTextContent('Welcome')
    expect(rail.querySelector('[data-step="welcome"]')).toHaveAttribute('aria-current', 'step')
  })

  it('clicking a step in the rail is ignored while busy', async () => {
    let finishWork
    show({ startStep: 'about' })
    act(() => { seen.about.setOnContinue(() => new Promise(r => { finishWork = r })) })
    allow()
    fireEvent.click(button('Continue'))
    const rail = screen.getByRole('navigation', { name: 'Setup progress' })
    const browserBtn = within(rail).getByRole('button', { name: /Browser/ })
    expect(browserBtn).toBeDisabled()
    fireEvent.click(browserBtn)
    expect(heading()).toHaveTextContent('About you')
    await act(async () => { finishWork(false) })
    expect(browserBtn).toBeEnabled()
  })

  it('Skip setup completes onboarding and calls onFinish in full mode', async () => {
    let resolveComplete
    actions.complete = vi.fn(() => new Promise(r => { resolveComplete = r }))
    show({ startStep: 'welcome' })
    const skipBtn = button('Skip setup')
    expect(skipBtn).toBeInTheDocument()
    fireEvent.click(skipBtn)
    // disabled while busy to prevent double-clicks
    expect(skipBtn).toBeDisabled()
    fireEvent.click(skipBtn)
    expect(actions.complete).toHaveBeenCalledTimes(1)
    expect(actions.onFinish).not.toHaveBeenCalled()
    await act(async () => { resolveComplete({ ok: true }) })
    expect(actions.onFinish).toHaveBeenCalledTimes(1)
    expect(actions.onFinish).toHaveBeenCalledWith(undefined)
  })

  it('Skip setup stays on the step and shows the error when complete fails', async () => {
    actions.complete = vi.fn(() => Promise.resolve({ ok: false, loginRequired: false, message: 'disk full' }))
    show({ startStep: 'system' })
    fireEvent.click(button('Skip setup'))
    await flush()
    expect(actions.complete).toHaveBeenCalledTimes(1)
    expect(actions.onFinish).not.toHaveBeenCalled()
    expect(heading()).toHaveTextContent('System check')
    expect(screen.getByRole('alert')).toHaveTextContent('disk full')
  })

  it('Skip setup is hidden when opened over the app with Back to MonoAgent', () => {
    show({ startStep: 'system', over: true, onBack: vi.fn() })
    expect(button('Back to MonoAgent')).toBeInTheDocument()
    expect(button('Skip setup')).toBeNull()
  })
})
