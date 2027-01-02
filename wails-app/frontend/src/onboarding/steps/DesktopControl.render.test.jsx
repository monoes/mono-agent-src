// @vitest-environment jsdom
// Step "Let agents use your Mac": the helper's two permissions. The bindings
// are faked; no System Settings pane is ever opened from here.
import React from 'react'
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import '@testing-library/jest-dom/vitest'
import { render, screen, fireEvent, cleanup, act } from '@testing-library/react'
import i18n from '../../i18n.js'

vi.mock('../../wailsjs/runtime/runtime', () => ({ ClipboardSetText: vi.fn() }))
vi.mock('../../wailsjs/go/main/App', () => ({
  GetDesktopPermissions: vi.fn(),
  OpenDesktopPermissionPane: vi.fn(),
  RevealDesktopHelper: vi.fn(),
  ShowDesktopGuide: vi.fn(),
  CloseDesktopGuide: vi.fn(),
  RestartDesktopHelper: vi.fn(),
  InstallDesktopHelper: vi.fn(),
}))

import * as Go from '../../wailsjs/go/main/App'
import * as Runtime from '../../wailsjs/runtime/runtime'
import DesktopControl, { DESKTOP_POLL_MS } from './DesktopControl.jsx'

const HELPER = '/Applications/MonoAgent Desktop Helper.app'
const perms = (o = {}) => ({
  installed: true, preview: false, helperName: 'MonoAgent Desktop Helper', helperPath: HELPER,
  macos: '27.3', controlPane: 'systemOverride', screenLocked: false,
  screenRecording: 'missing', control: 'missing', inputMonitoring: 'missing', statusError: '', ...o,
})

let props
beforeEach(async () => {
  await i18n.changeLanguage('en')
  vi.useFakeTimers()
  window.runtime = {}
  Go.GetDesktopPermissions.mockResolvedValue(perms())
  Go.OpenDesktopPermissionPane.mockResolvedValue(undefined)
  Go.RevealDesktopHelper.mockResolvedValue(undefined)
  Go.ShowDesktopGuide.mockResolvedValue(undefined)
  Go.CloseDesktopGuide.mockResolvedValue(undefined)
  Go.RestartDesktopHelper.mockResolvedValue(undefined)
  props = { reload: vi.fn(() => Promise.resolve({ ok: true })), setCanContinue: vi.fn() }
})
afterEach(() => { cleanup(); vi.useRealTimers(); vi.clearAllMocks(); delete window.runtime })

const tick = (ms = 0) => act(async () => { await vi.advanceTimersByTimeAsync(ms) })
const show = async () => { const r = render(<DesktopControl {...props} />); await tick(); return r }
const next = async (o) => { Go.GetDesktopPermissions.mockResolvedValue(perms(o)); await tick(DESKTOP_POLL_MS) }
const row = (grant) => document.querySelector(`[data-grant="${grant}"]`)
const click = async (name) => { fireEvent.click(screen.getByRole('button', { name })); await tick() }

describe('the desktop control step', () => {
  it('says honestly what the permissions allow', async () => {
    await show()
    expect(screen.getByText(/full control of this Mac/i)).toBeInTheDocument()
  })

  it('asks for Screen Recording first and opens its pane', async () => {
    await show()
    expect(row('screenRecording')).toHaveAttribute('aria-current', 'step')
    await click('Open Screen Recording settings')
    expect(Go.OpenDesktopPermissionPane).toHaveBeenCalledWith('screenRecording')
    await click('Show the helper in Finder')
    expect(Go.RevealDesktopHelper).toHaveBeenCalled()
    await click('Copy path')
    expect(Runtime.ClipboardSetText).toHaveBeenCalledWith(HELPER)
    expect(props.setCanContinue).toHaveBeenLastCalledWith(false)
  })

  it('moves on by itself as each permission is granted', async () => {
    await show()
    await next({ screenRecording: 'granted' })
    expect(row('screenRecording')).toHaveTextContent('Granted')
    expect(row('control')).toHaveAttribute('aria-current', 'step')
    expect(props.reload).not.toHaveBeenCalled()

    await next({ screenRecording: 'granted', control: 'granted' })
    // The stop key is recommended: the step can be left, and it is asked next.
    expect(props.setCanContinue).toHaveBeenLastCalledWith(true)
    expect(props.reload).toHaveBeenCalledTimes(1)
    expect(row('inputMonitoring')).toHaveAttribute('aria-current', 'step')

    await next({ screenRecording: 'granted', control: 'granted', inputMonitoring: 'granted' })
    expect(screen.getByText(/all permissions are granted/i)).toBeInTheDocument()
    expect(props.reload).toHaveBeenCalledTimes(1)
    const reads = Go.GetDesktopPermissions.mock.calls.length
    await tick(DESKTOP_POLL_MS * 3)
    expect(Go.GetDesktopPermissions.mock.calls.length).toBe(reads)
  })

  it('shows the draggable card and takes it to each next pane by itself', async () => {
    await show()
    expect(Go.ShowDesktopGuide).not.toHaveBeenCalled()
    await click('Open Screen Recording settings')
    expect(Go.ShowDesktopGuide).toHaveBeenLastCalledWith('Allow Screen Recording', expect.stringContaining('Drag'), 'Drag me into the list')
    await next({ screenRecording: 'granted' })
    expect(Go.OpenDesktopPermissionPane).toHaveBeenLastCalledWith('control')
    expect(Go.ShowDesktopGuide).toHaveBeenLastCalledWith('Allow Control of your Mac', expect.stringContaining('Override System Protections'), 'Drag me into the list')
    await next({ screenRecording: 'granted', control: 'granted' })
    expect(Go.OpenDesktopPermissionPane).toHaveBeenLastCalledWith('inputMonitoring')
    Go.CloseDesktopGuide.mockClear()
    await next({ screenRecording: 'granted', control: 'granted', inputMonitoring: 'granted' })
    expect(Go.CloseDesktopGuide).toHaveBeenCalled()
  })

  it('takes the card away when it leaves the screen', async () => {
    const r = await show()
    await click('Open Screen Recording settings')
    r.unmount()
    expect(Go.CloseDesktopGuide).toHaveBeenCalled()
  })

  it('installs the bundled helper, asking by default, then reads it', async () => {
    Go.GetDesktopPermissions.mockResolvedValue(perms({ installed: false, bundled: true }))
    Go.InstallDesktopHelper.mockResolvedValue(undefined)
    await show()
    expect(screen.getByRole('checkbox')).not.toBeChecked()
    Go.GetDesktopPermissions.mockResolvedValue(perms())
    await click('Install the helper')
    expect(Go.InstallDesktopHelper).toHaveBeenCalledWith(false)
    expect(row('screenRecording')).toHaveAttribute('aria-current', 'step')
  })

  it('warns before installing with no approval prompts', async () => {
    Go.GetDesktopPermissions.mockResolvedValue(perms({ installed: false, bundled: true }))
    Go.InstallDesktopHelper.mockRejectedValue('cancelled')
    await show()
    fireEvent.click(screen.getByRole('checkbox'))
    expect(screen.getByRole('alert')).toHaveTextContent('without asking')
    await click('Install the helper')
    expect(Go.InstallDesktopHelper).toHaveBeenCalledWith(true)
    expect(document.body.textContent).toContain('cancelled')
  })

  it('restarts the helper so a new permission takes effect', async () => {
    await show()
    await click('I added it: check again')
    expect(Go.RestartDesktopHelper).toHaveBeenCalled()
  })

  it('on macOS 27.3 walks through the override pane and warns off Choose Apps', async () => {
    Go.GetDesktopPermissions.mockResolvedValue(perms({ screenRecording: 'granted' }))
    await show()
    const body = document.body.textContent
    expect(body).toContain('Privacy & Security > System & App Protection Override')
    expect(body).toContain('Override System Protections')
    expect(screen.getByText(/do not click “Choose Apps”/i)).toBeInTheDocument()
    await click('Open System & App Protection Override settings')
    expect(Go.OpenDesktopPermissionPane).toHaveBeenCalledWith('control')
  })

  it.each([
    ['accessibility', 'Privacy & Security > Accessibility'],
    ['deviceControl', 'Privacy & Security > Device Control and Data Access'],
  ])('names the %s pane', async (controlPane, where) => {
    Go.GetDesktopPermissions.mockResolvedValue(perms({ controlPane, screenRecording: 'granted' }))
    await show()
    expect(document.body.textContent).toContain(where)
    expect(screen.queryByText(/Choose Apps/)).not.toBeInTheDocument()
  })

  it('names every pane when the macOS version is unknown', async () => {
    Go.GetDesktopPermissions.mockResolvedValue(perms({ controlPane: 'unknown', screenRecording: 'granted' }))
    await show()
    for (const name of ['Accessibility', 'Device Control and Data Access', 'System & App Protection Override']) {
      expect(document.body.textContent).toContain(name)
    }
  })

  it('shows a locked screen as its own state and carries on after unlock', async () => {
    Go.GetDesktopPermissions.mockResolvedValue(perms({ screenLocked: true, screenRecording: 'unknown', control: 'unknown' }))
    await show()
    expect(screen.getByRole('heading', { name: 'Your screen is locked' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /Open .* settings/ })).not.toBeInTheDocument()
    expect(props.setCanContinue).toHaveBeenLastCalledWith(false)
    await next({})
    expect(screen.queryByRole('heading', { name: 'Your screen is locked' })).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Open Screen Recording settings' })).toBeInTheDocument()
  })

  it('never shows granted when the helper cannot be asked', async () => {
    Go.GetDesktopPermissions.mockResolvedValue(perms({ statusError: 'helper is not running', screenRecording: 'unknown', control: 'unknown' }))
    await show()
    expect(screen.getByRole('alert')).toHaveTextContent('helper is not running')
    expect(row('screenRecording')).toHaveTextContent('Can’t check')
    expect(screen.queryByText('Granted')).not.toBeInTheDocument()
    expect(props.setCanContinue).toHaveBeenLastCalledWith(false)
  })

  it('shows a failed read and a failed open, and keeps reading', async () => {
    Go.GetDesktopPermissions.mockRejectedValue('reading failed')
    await show()
    expect(screen.getByRole('alert')).toHaveTextContent('reading failed')
    await next({})
    Go.OpenDesktopPermissionPane.mockRejectedValue('open failed')
    await click('Open Screen Recording settings')
    expect(screen.getByRole('alert')).toHaveTextContent('open failed')
  })

  it('marks the preview', async () => {
    Go.GetDesktopPermissions.mockResolvedValue(perms({ preview: true }))
    await show()
    expect(screen.getByText(/development preview/i)).toBeInTheDocument()
  })

  it('has a decorative animation that can be paused', async () => {
    await show()
    const demo = document.querySelector('.onb-desk-demo')
    expect(demo).toHaveAttribute('aria-hidden', 'true')
    await click('Pause animation')
    expect(demo).toHaveClass('paused')
    await click('Play animation')
    expect(demo).not.toHaveClass('paused')
  })

  it('stops reading when it leaves the screen', async () => {
    const r = await show()
    r.unmount()
    const reads = Go.GetDesktopPermissions.mock.calls.length
    await tick(DESKTOP_POLL_MS * 3)
    expect(Go.GetDesktopPermissions.mock.calls.length).toBe(reads)
  })
})

describe('updating the helper', () => {
  beforeEach(() => { Go.InstallDesktopHelper.mockResolvedValue(undefined) })

  it('is not offered when the installed helper is the shipped one', async () => {
    await show()
    expect(screen.queryByRole('button', { name: 'Update the helper' })).not.toBeInTheDocument()
  })

  it('is offered for another one, keeps the rules and warns about the permissions', async () => {
    Go.GetDesktopPermissions.mockResolvedValue(perms({ outdated: true, screenRecording: 'granted', control: 'granted', inputMonitoring: 'granted' }))
    await show()
    expect(screen.getByText(/asks for the helper’s permissions again/)).toBeInTheDocument()
    Go.GetDesktopPermissions.mockResolvedValue(perms())
    await click('Update the helper')
    expect(Go.InstallDesktopHelper).toHaveBeenCalledWith(false)
    expect(screen.queryByRole('button', { name: 'Update the helper' })).not.toBeInTheDocument()
  })
})
