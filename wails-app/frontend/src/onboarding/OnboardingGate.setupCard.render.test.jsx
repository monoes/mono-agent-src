// @vitest-environment jsdom
// The whole "setup closes, the dashboard card reads again" path through the
// real pieces: the real OnboardingGate over an app showing the real Finish
// setup card, with only the Go bindings mocked. A row of the card opens setup
// at its step; closing setup makes the card on screen read the state again
// and show the new answer.
import React from 'react'
import { describe, it, expect, vi, beforeAll, beforeEach, afterEach, afterAll } from 'vitest'
import '@testing-library/jest-dom/vitest'
import { render, screen, fireEvent, cleanup, waitFor } from '@testing-library/react'

const go = vi.hoisted(() => ({
  IsReady: vi.fn(() => Promise.resolve(true)),
  GetOnboardingState: vi.fn(),
  GetOnboardingStateFull: vi.fn(),
  MarkOnboardingStep: vi.fn(() => Promise.resolve()),
  SkipOnboardingStep: vi.fn(() => Promise.resolve()),
  CompleteOnboarding: vi.fn(() => Promise.resolve()),
  RestartOnboarding: vi.fn(() => Promise.resolve()),
}))
vi.mock('../wailsjs/go/main/App', () => go)
vi.mock('../App.jsx', async () => {
  const { default: FinishSetupCard } = await import('../pages/dashboard/FinishSetupCard.jsx')
  return { default: function DashboardOnly() { return <FinishSetupCard /> } }
})

import i18n from '../i18n.js'
import OnboardingGate from './OnboardingGate.jsx'
import { STEP_COMPONENTS } from './Onboarding.jsx'
import { resetSetupSession } from '../pages/dashboard/setupSession.js'

const IDS = ['welcome', 'system', 'profile', 'about', 'monomind', 'agents', 'browser', 'permissions', 'firstRun', 'finish']
const original = { ...STEP_COMPONENTS }
beforeAll(() => {
  for (const id of IDS) STEP_COMPONENTS[id] = function StubStep() { return <div data-testid={`step-${id}`} /> }
})
afterAll(() => { Object.assign(STEP_COMPONENTS, original) })

const stateOf = (todo) => ({ completed: true, currentStep: 'finish', profileId: 'p1', steps: IDS.map(id => ({ id, status: todo.includes(id) ? 'todo' : 'done' })) })

beforeEach(async () => {
  await i18n.changeLanguage('en')
  localStorage.clear()
  resetSetupSession()
})
afterEach(() => { cleanup(); vi.clearAllMocks() })

describe('the real gate over the real Finish setup card', () => {
  it('closing setup makes the card on screen read the state again and show the new answer', async () => {
    go.GetOnboardingState.mockResolvedValue(stateOf(['monomind', 'browser']))
    go.GetOnboardingStateFull.mockResolvedValue(stateOf(['monomind', 'browser']))
    render(<OnboardingGate banners={null} />)
    const card = await screen.findByTestId('finish-setup')
    expect(card).toHaveTextContent('6 of 8')
    fireEvent.click(screen.getByRole('button', { name: i18n.t('onboarding.finishCard.openStep', { name: 'monomind' }) }))
    expect(await screen.findByTestId('step-monomind')).toBeInTheDocument()

    // monomind was turned on while setup was open
    go.GetOnboardingStateFull.mockResolvedValue(stateOf(['browser']))
    const reads = go.GetOnboardingStateFull.mock.calls.length
    expect(screen.getByTestId('finish-setup')).toHaveTextContent('6 of 8') // nothing read it yet

    fireEvent.click(screen.getByRole('button', { name: 'Back to MonoAgent' }))
    await waitFor(() => expect(screen.getByTestId('finish-setup')).toHaveTextContent('7 of 8'))
    expect(go.GetOnboardingStateFull.mock.calls.length).toBeGreaterThan(reads)
    expect(screen.queryByRole('button', { name: i18n.t('onboarding.finishCard.openStep', { name: 'monomind' }) })).not.toBeInTheDocument()
  })
})
