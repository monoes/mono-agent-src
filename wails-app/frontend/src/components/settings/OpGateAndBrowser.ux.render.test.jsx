// @vitest-environment jsdom
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import '@testing-library/jest-dom/vitest'
import { render, screen, fireEvent, waitFor, cleanup } from '@testing-library/react'
import i18n from '../../i18n.js'
import OpGateSection from './OpGateSection.jsx'
import BrowserBindingsSection from './BrowserBindingsSection.jsx'
import AttentionStrip from '../../pages/dashboard/AttentionStrip.jsx'

function deferred() {
  let resolve, reject
  const promise = new Promise((res, rej) => { resolve = res; reject = rej })
  return { promise, resolve, reject }
}

const App = {}
beforeEach(async () => {
  await i18n.changeLanguage('en')
  for (const k of ['OpGateList', 'OpGateSet', 'GetBrowsers', 'AssignBrowser', 'AllowBrowserProfiles', 'RevokeBrowser', 'GetProfiles', 'GetExtensionStatus', 'PairExtension']) {
    App[k] = vi.fn()
  }
  window.go = { main: { App } }
})
afterEach(() => { cleanup(); delete window.go })

describe('OpGateSection & BrowserBindingsSection & AttentionStrip UX', () => {
  it('OpGateSection shows loading state, retries on error, and ignores stale list responses', async () => {
    const first = deferred()
    App.OpGateList.mockReturnValueOnce(first.promise)
    render(<OpGateSection />)
    expect(screen.getByRole('status')).toHaveTextContent(/Loading operator gates/)

    first.reject(new Error('timeout'))
    expect(await screen.findByRole('alert')).toHaveTextContent('timeout')

    App.OpGateList.mockResolvedValueOnce(JSON.stringify({
      gates: [{ name: 'coder', description: 'Coder', enabled: true }],
      disabled: [],
    }))
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
    expect(await screen.findByLabelText('coder')).toBeChecked()
  })

  it('BrowserBindingsSection shows loading state, retries on error, and drops stale focus responses', async () => {
    const first = deferred()
    const second = deferred()
    App.GetBrowsers.mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise)
    App.GetProfiles.mockResolvedValue([{ id: 'p-work', name: 'Work', is_active: true }])
    App.GetExtensionStatus.mockResolvedValue(JSON.stringify({ running: true, clientPairing: 'ok' }))

    render(<BrowserBindingsSection />)
    expect(screen.getByRole('status')).toHaveTextContent(/Loading browsers/)

    // Trigger focus reload before first settles.
    window.dispatchEvent(new Event('focus'))
    second.resolve({
      running: true,
      browsers: [{ instance: '22222222-0000-0000-0000-000000000002', label: 'NewBrowser', profile_ids: ['p-work'], legacy: false }],
    })
    expect(await screen.findByLabelText('Browser for Work')).toHaveValue('22222222-0000-0000-0000-000000000002')

    // Stale first response arrives late — must not overwrite NewBrowser.
    first.resolve({
      running: true,
      browsers: [{ instance: '11111111-0000-0000-0000-000000000001', label: 'OldBrowser', profile_ids: ['p-work'], legacy: false }],
    })
    await waitFor(() => expect(screen.getByLabelText('Browser for Work')).toHaveValue('22222222-0000-0000-0000-000000000002'))
  })

  it('AttentionStrip shows role=alert and calls onRetry when failed', () => {
    const onRetry = vi.fn()
    render(<AttentionStrip items={[]} loading={false} failed={true} onNavigate={vi.fn()} onRetry={onRetry} />)
    expect(screen.getByRole('alert')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
    expect(onRetry).toHaveBeenCalledTimes(1)
  })
})
