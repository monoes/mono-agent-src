// @vitest-environment jsdom
import React from 'react'
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import '@testing-library/jest-dom/vitest'
import { render, screen, fireEvent, waitFor, cleanup, within } from '@testing-library/react'
import BrowserBindingsSection from './BrowserBindingsSection.jsx'
import { confirm } from '../ConfirmDialog.jsx'
vi.mock('react-i18next', () => ({ useTranslation: () => ({ t: (k) => k }) }))
vi.mock('../ConfirmDialog.jsx', () => ({ confirm: vi.fn() }))

const App = {}
beforeEach(() => {
  for (const k of ['GetBrowsers', 'AssignBrowser', 'AllowBrowserProfiles', 'RevokeBrowser', 'GetProfiles', 'GetExtensionStatus', 'PairExtension']) App[k] = vi.fn()
  window.go = { main: { App } }
  confirm.mockReset().mockResolvedValue(true)
  App.GetProfiles.mockResolvedValue([{ id: 'p-work', name: 'Work' }, { id: 'p-home', name: 'Personal' }])
})
afterEach(() => { cleanup(); delete window.go })

const INSTANCE = '3f2a91c0-0000-4000-8000-000000000001'
const TITLE = 'Edge · 3f2a91c0'
const pairing = (over) => ({ id: 'aaaa1111bbbb', label: 'Edge', instance: INSTANCE, restricted: true, allowed_profiles: [], any: false, ...over })
const report = (over = {}, running = []) => {
  const p = pairing(over)
  return {
    running: true, paired: [p], paired_error: '',
    browsers: [{ instance: INSTANCE, label: 'Edge', version: '1.12.0', legacy: false, profile_ids: running, paired_id: p.id, restricted: p.restricted, allowed_profiles: p.allowed_profiles, any: p.any }],
  }
}
async function mount(r) {
  App.GetBrowsers.mockResolvedValue(r)
  render(<BrowserBindingsSection />)
  return screen.findByLabelText(`Access for ${TITLE}`)
}
const pick = (select, value) => fireEvent.change(select, { target: { value } })
const box = (name) => within(screen.getByRole('group')).getByLabelText(name)

describe('Browser access', () => {
  it.each([
    ['none', {}, 'Restricted: nothing yet'],
    ['specific', { allowed_profiles: ['p-work'] }, 'Restricted: 1 profile allowed'],
    ['specific', { allowed_profiles: ['p-work', 'p-home', 'p-deleted'] }, 'Restricted: 2 profiles allowed'],
    ['any', { restricted: false, any: true }, 'Any profile'],
  ])('shows mode %s for %o', async (mode, over, status) => {
    const select = await mount(report(over))
    expect(select).toHaveValue(mode)
    expect(screen.getByTestId('access-status')).toHaveTextContent(status)
    expect(screen.getByText(/paired as Edge \(aaaa1111\)/)).toBeInTheDocument()
    expect(screen.getByText(/extension 1\.12\.0/)).toBeInTheDocument()
  })

  it('switches to any profile and to none, then reloads', async () => {
    const select = await mount(report({ allowed_profiles: ['p-work'] }))
    pick(select, 'any')
    await waitFor(() => expect(App.AllowBrowserProfiles).toHaveBeenCalledWith('aaaa1111bbbb', [], true))
    await waitFor(() => expect(App.GetBrowsers).toHaveBeenCalledTimes(2))
    await waitFor(() => expect(select).toBeEnabled())
    pick(select, 'none')
    await waitFor(() => expect(App.AllowBrowserProfiles).toHaveBeenLastCalledWith('aaaa1111bbbb', [], false))
    expect(confirm).not.toHaveBeenCalled()
  })

  it('from none, "specific" stores nothing until a profile is ticked', async () => {
    const select = await mount(report())
    pick(select, 'specific')
    expect(await screen.findByRole('group')).toBeInTheDocument()
    expect(App.AllowBrowserProfiles).not.toHaveBeenCalled()
    fireEvent.click(box('Personal'))
    await waitFor(() => expect(App.AllowBrowserProfiles).toHaveBeenCalledWith('aaaa1111bbbb', ['p-home'], false))
  })

  it('from any, "specific" starts with the profiles the browser runs', async () => {
    pick(await mount(report({ restricted: false, any: true }, ['p-work'])), 'specific')
    await waitFor(() => expect(App.AllowBrowserProfiles).toHaveBeenCalledWith('aaaa1111bbbb', ['p-work'], false))
    expect(confirm).not.toHaveBeenCalled()
  })

  it('adds and removes one profile, keeping the others and dropping deleted ones', async () => {
    await mount(report({ allowed_profiles: ['p-deleted', 'p-work'] }))
    expect(box('Work')).toBeChecked()
    expect(box('Personal')).not.toBeChecked()
    fireEvent.click(box('Personal'))
    await waitFor(() => expect(App.AllowBrowserProfiles).toHaveBeenCalledWith('aaaa1111bbbb', ['p-work', 'p-home'], false))
    await waitFor(() => expect(box('Work')).toBeEnabled())
    fireEvent.click(box('Work'))
    await waitFor(() => expect(App.AllowBrowserProfiles).toHaveBeenLastCalledWith('aaaa1111bbbb', [], false))
  })

  it('asks before taking away a profile the browser is assigned to', async () => {
    confirm.mockResolvedValue(false)
    const select = await mount(report({ allowed_profiles: ['p-work'] }, ['p-work']))
    pick(select, 'none')
    await waitFor(() => expect(confirm).toHaveBeenCalledWith(expect.stringContaining('assigned to Work'), { defaultCancel: true }))
    expect(App.AllowBrowserProfiles).not.toHaveBeenCalled()
    expect(select).toHaveValue('specific')
  })

  it('revokes only after confirmation', async () => {
    confirm.mockResolvedValueOnce(false)
    await mount(report())
    const button = screen.getByRole('button', { name: `Revoke ${TITLE}` })
    fireEvent.click(button)
    await waitFor(() => expect(confirm).toHaveBeenCalledTimes(1))
    expect(App.RevokeBrowser).not.toHaveBeenCalled()
    fireEvent.click(button)
    await waitFor(() => expect(App.RevokeBrowser).toHaveBeenCalledWith('aaaa1111bbbb'))
    await waitFor(() => expect(App.GetBrowsers).toHaveBeenCalledTimes(2))
  })

  it('keeps a failure on screen after the reload', async () => {
    App.AllowBrowserProfiles.mockRejectedValue(new Error('no such paired browser'))
    pick(await mount(report()), 'any')
    expect(await screen.findByRole('alert')).toHaveTextContent('no such paired browser')
    expect(App.GetBrowsers).toHaveBeenCalledTimes(2)
  })

  it('manages a paired browser that is not connected', async () => {
    await mount({ running: false, hint: 'No bridge', browsers: [], paired: [pairing()], paired_error: '' })
    expect(screen.getByText(/not connected/)).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: `Revoke ${TITLE}` }))
    await waitFor(() => expect(App.RevokeBrowser).toHaveBeenCalledWith('aaaa1111bbbb'))
  })

  it('offers no controls for a browser without a pairing, and reports an unreadable list', async () => {
    const r = report()
    App.GetBrowsers.mockResolvedValue({ ...r, paired: [], browsers: [{ ...r.browsers[0], paired_id: '' }] })
    render(<BrowserBindingsSection />)
    expect(await screen.findByText(/no pairing of its own/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /Revoke/ })).toBeNull()
    cleanup()
    App.GetBrowsers.mockResolvedValue({ ...r, paired: [], paired_error: 'state locked', browsers: [{ ...r.browsers[0], paired_id: '' }] })
    render(<BrowserBindingsSection />)
    expect(await screen.findByRole('alert')).toHaveTextContent('state locked')
    expect(screen.queryByText(/no pairing of its own/)).toBeNull()
  })
})
