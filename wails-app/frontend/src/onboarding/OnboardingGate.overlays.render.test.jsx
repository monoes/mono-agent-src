// @vitest-environment jsdom
// Setup over the running app: the app's overlays that render straight on the
// page body (a chat file preview, a dropdown) are inert while setup is open,
// one that mounts while it is open too, and Escape goes to setup only, even
// though the preview listens for it on document in the capture phase.
import React, { useContext, useState } from 'react'
import { createPortal } from 'react-dom'
import { describe, it, expect, vi, beforeAll, beforeEach, afterEach, afterAll } from 'vitest'
import '@testing-library/jest-dom/vitest'
import { render, screen, fireEvent, cleanup, act, waitFor } from '@testing-library/react'

const go = vi.hoisted(() => ({
  IsReady: vi.fn(() => Promise.resolve(true)),
  GetOnboardingState: vi.fn(),
  GetOnboardingStateFull: vi.fn(),
  MarkOnboardingStep: vi.fn(() => Promise.resolve()),
  SkipOnboardingStep: vi.fn(() => Promise.resolve()),
  CompleteOnboarding: vi.fn(() => Promise.resolve()),
  RestartOnboarding: vi.fn(() => Promise.resolve()),
  ReadChatMarkdown: vi.fn(() => Promise.resolve('# Notes')),
}))
vi.mock('../wailsjs/go/main/App', () => go)
const fake = vi.hoisted(() => ({ closes: 0, showLate: null }))
vi.mock('../App.jsx', async () => {
  const { OnboardingContext } = await import('./onboardingContext.js')
  const { ChatFilePreview } = await import('../components/chat/ChatFilePreview.jsx')
  return {
    default: function FakeApp() {
      const { openOnboarding } = useContext(OnboardingContext)
      const [preview, setPreview] = useState(true)
      const [late, setLate] = useState(false)
      fake.showLate = () => setLate(true)
      return (
        <div data-testid="app">
          <button type="button" onClick={() => openOnboarding()}>reopen at current</button>
          {createPortal(<div data-testid="dropdown">profiles</div>, document.body)}
          {late && createPortal(<div data-testid="late-overlay">late</div>, document.body)}
          {preview && <ChatFilePreview conversationId="c1" token="t1" label="notes.md" onReveal={() => {}} onClose={() => { fake.closes += 1; setPreview(false) }} />}
        </div>
      )
    },
  }
})

import i18n from '../i18n.js'
import OnboardingGate from './OnboardingGate.jsx'
import { STEP_COMPONENTS } from './Onboarding.jsx'

const IDS = ['welcome', 'system', 'profile', 'about', 'monomind', 'agents', 'browser', 'permissions', 'firstRun', 'finish']
const original = { ...STEP_COMPONENTS }
beforeAll(() => {
  for (const id of IDS) STEP_COMPONENTS[id] = function StubStep() { return <div data-testid={`step-${id}`} /> }
})
afterAll(() => { Object.assign(STEP_COMPONENTS, original) })

beforeEach(async () => {
  await i18n.changeLanguage('en')
  fake.closes = 0
  go.GetOnboardingState.mockResolvedValue({ completed: true, currentStep: 'agents', profileId: 'p1', steps: IDS.map(id => ({ id, status: 'done' })) })
  go.GetOnboardingStateFull.mockImplementation(() => go.GetOnboardingState())
})
afterEach(() => { cleanup(); vi.clearAllMocks() })

// The direct child of the page body an element sits in.
const bodyChild = (el) => { let cur = el; while (cur.parentElement !== document.body) cur = cur.parentElement; return cur }
const reopen = async () => {
  fireEvent.click(await screen.findByText('reopen at current'))
  expect(await screen.findByTestId('step-agents')).toBeInTheDocument()
}

describe('setup over the app and the app overlays on the page body', () => {
  it('makes every overlay outside setup inert, including one that mounts while setup is open, and undoes it on close', async () => {
    render(<OnboardingGate banners={null} />)
    await screen.findByTestId('chat-file-preview')
    await reopen()
    const preview = bodyChild(screen.getByTestId('chat-file-preview'))
    const dropdown = bodyChild(screen.getByTestId('dropdown'))
    expect(preview).toHaveAttribute('inert')
    expect(preview).toHaveAttribute('aria-hidden', 'true')
    expect(dropdown).toHaveAttribute('inert')
    expect(bodyChild(screen.getByTestId('step-agents'))).not.toHaveAttribute('inert')
    act(() => fake.showLate())
    await waitFor(() => expect(bodyChild(screen.getByTestId('late-overlay'))).toHaveAttribute('inert'))

    fireEvent.click(screen.getByRole('button', { name: 'Back to MonoAgent' }))
    expect(screen.queryByTestId('step-agents')).not.toBeInTheDocument()
    expect(preview).not.toHaveAttribute('inert')
    expect(preview).not.toHaveAttribute('aria-hidden')
    expect(dropdown).not.toHaveAttribute('inert')
    expect(bodyChild(screen.getByTestId('late-overlay'))).not.toHaveAttribute('inert')
  })

  it('Escape closes setup and leaves the app preview open', async () => {
    render(<OnboardingGate banners={null} />)
    await screen.findByTestId('chat-file-preview')
    await reopen()
    fireEvent.keyDown(document.getElementById('onb-step-title'), { key: 'Escape' })
    expect(screen.queryByTestId('step-agents')).not.toBeInTheDocument()
    expect(fake.closes).toBe(0)
    expect(screen.getByTestId('chat-file-preview')).toBeInTheDocument()
    // with setup closed, Escape is the preview's again
    fireEvent.keyDown(screen.getByTestId('chat-file-preview'), { key: 'Escape' })
    expect(fake.closes).toBe(1)
  })
})
