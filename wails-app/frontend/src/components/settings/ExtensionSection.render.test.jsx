// @vitest-environment jsdom
import React from 'react'
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import '@testing-library/jest-dom/vitest'
import { render, screen, fireEvent, waitFor, cleanup } from '@testing-library/react'
import '../../i18n.js'

const App = {}
beforeEach(() => {
  for (const k of ['GetExtensionInfo', 'InstallExtension']) App[k] = vi.fn()
  window.go = { main: { App } }
})
afterEach(() => { cleanup(); delete window.go })

const info = { path: '/home/u/.monoagent/extension', installed: true, current: true, version: '1.5.0' }

async function mount() {
  const { default: ExtensionSection } = await import('./ExtensionSection.jsx')
  render(<ExtensionSection />)
}

describe('ExtensionSection', () => {
  it('shows the folder to load and the steps to load it unpacked', async () => {
    App.GetExtensionInfo.mockResolvedValue(info)
    await mount()
    expect(await screen.findByTestId('extension-path')).toHaveTextContent(info.path)
    expect(screen.getByText(/Load unpacked/)).toBeInTheDocument()
    expect(screen.getByText(/Developer mode/)).toBeInTheDocument()
  })

  it('names any Chromium-based browser, with each extensions page address', async () => {
    App.GetExtensionInfo.mockResolvedValue(info)
    await mount()
    await screen.findByTestId('extension-path')
    const card = screen.getByTestId('extension-section')
    expect(card).toHaveTextContent(/any Chromium-based browser/)
    expect(card).not.toHaveTextContent(/Chrome or Edge/)
    for (const url of ['chrome://extensions', 'edge://extensions', 'brave://extensions', 'arc://extensions', 'vivaldi://extensions', 'opera://extensions']) {
      expect(card).toHaveTextContent(url)
    }
    expect(card).toHaveTextContent(/in Edge, the left sidebar/)
  })

  it('spells the brand MonoAgent', async () => {
    App.GetExtensionInfo.mockResolvedValue(info)
    await mount()
    await screen.findByTestId('extension-path')
    const text = screen.getByTestId('extension-section').textContent
    expect(text).toMatch(/MonoAgent browses through this extension/)
    // the brand, not a path (~/.monoagent) or the CLI (monoagentcli)
    expect(text.replace(/\.monoagent|monoagentcli/g, '')).not.toMatch(/Mono Agent|Monoagent|monoAgent|monoagent/)
  })

  it('reinstalls on request and shows the answer', async () => {
    App.GetExtensionInfo.mockResolvedValue(info)
    App.InstallExtension.mockResolvedValue({ ...info, version: '1.6.0' })
    await mount()
    await screen.findByTestId('extension-path')
    fireEvent.click(screen.getByRole('button', { name: 'Reinstall' }))
    await waitFor(() => expect(screen.getByText(/Version 1.6.0/)).toBeInTheDocument())
  })

  it('offers Install when nothing is unpacked, and does not unpack on its own', async () => {
    App.GetExtensionInfo.mockResolvedValue({ ...info, installed: false, current: false, version: '' })
    await mount()
    expect(await screen.findByTestId('extension-stale')).toHaveTextContent(/not unpacked yet/)
    expect(screen.getByRole('button', { name: 'Install' })).toBeInTheDocument()
    expect(App.InstallExtension).not.toHaveBeenCalled()
  })

  it('offers Update when the unpacked copy is not the shipped one', async () => {
    App.GetExtensionInfo.mockResolvedValue({ ...info, current: false })
    await mount()
    expect(await screen.findByRole('button', { name: 'Update' })).toBeInTheDocument()
  })

  it('shows the CLI error instead of a path', async () => {
    App.GetExtensionInfo.mockRejectedValue(new Error('sign in first'))
    await mount()
    expect(await screen.findByRole('alert')).toHaveTextContent('sign in first')
    expect(screen.queryByTestId('extension-path')).toBeNull()
  })
})
