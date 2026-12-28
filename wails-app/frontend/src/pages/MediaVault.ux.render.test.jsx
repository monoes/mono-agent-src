// @vitest-environment jsdom
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import '@testing-library/jest-dom/vitest'
import { render, screen, fireEvent, waitFor, cleanup } from '@testing-library/react'
import i18n from '../i18n.js'

const WailsApp = vi.hoisted(() => ({
  GetVaultImages: vi.fn(),
  GetVaultStats: vi.fn(),
  GetVaultImageData: vi.fn(),
  DeleteVaultImage: vi.fn(),
  UpdateVaultImageLabel: vi.fn(),
  SaveVaultImageToFile: vi.fn(),
  OpenVaultFilePicker: vi.fn(),
  AddVaultImage: vi.fn(),
}))

let imagesChangedCb = null
vi.mock('../wailsjs/go/main/App', () => WailsApp)
vi.mock('../services/api.js', () => ({
  onImagesChanged: (cb) => { imagesChangedCb = cb; return () => { imagesChangedCb = null } },
}))
vi.mock('../components/ConfirmDialog.jsx', () => ({ confirm: vi.fn(() => Promise.resolve(true)) }))
vi.mock('../components/ImageEditorFullscreen', () => ({ default: () => null }))

import MediaVault from './MediaVault.jsx'
import ImageDetailModal from '../components/ImageDetailModal.jsx'

function deferred() {
  let resolve, reject
  const promise = new Promise((res, rej) => { resolve = res; reject = rej })
  return { promise, resolve, reject }
}

beforeEach(async () => {
  await i18n.changeLanguage('en')
  vi.clearAllMocks()
  imagesChangedCb = null
  WailsApp.GetVaultImageData.mockResolvedValue('data:image/png;base64,AAA')
})
afterEach(cleanup)

describe('MediaVault UX & reliability', () => {
  it('ignores a stale load that resolves after a newer refresh', async () => {
    const first = deferred()
    const second = deferred()
    WailsApp.GetVaultImages
      .mockReturnValueOnce(first.promise)
      .mockReturnValueOnce(second.promise)
    WailsApp.GetVaultStats
      .mockResolvedValueOnce({ count: 1, total_bytes: 100 })
      .mockResolvedValueOnce({ count: 1, total_bytes: 200 })

    render(<MediaVault />)
    // Trigger a newer load before the first settles.
    imagesChangedCb()
    second.resolve([{ id: 'img-2', label: 'Fresh', filename: 'fresh.png', source: 'upload', size_bytes: 200 }])
    expect(await screen.findByText('Fresh')).toBeInTheDocument()

    // Now the stale first load resolves — it must not overwrite 'Fresh'.
    first.resolve([{ id: 'img-1', label: 'Stale', filename: 'stale.png', source: 'upload', size_bytes: 100 }])
    await waitFor(() => expect(screen.getByText('Fresh')).toBeInTheDocument())
    expect(screen.queryByText('Stale')).toBeNull()
  })

  it('shows Retry on load error without a false empty state, and recovers', async () => {
    WailsApp.GetVaultImages.mockRejectedValueOnce(new Error('disk offline'))
    WailsApp.GetVaultStats.mockRejectedValueOnce(new Error('disk offline'))

    render(<MediaVault />)
    expect(await screen.findByRole('alert')).toHaveTextContent('disk offline')
    expect(screen.queryByText(/Nothing here yet/)).toBeNull()

    WailsApp.GetVaultImages.mockResolvedValueOnce([{ id: 'img-9', label: 'Recovered', filename: 'ok.png', source: 'upload', size_bytes: 50 }])
    WailsApp.GetVaultStats.mockResolvedValueOnce({ count: 1, total_bytes: 50 })
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
    expect(await screen.findByText('Recovered')).toBeInTheDocument()
  })

  it('provides an accessible search input with a clear button', async () => {
    WailsApp.GetVaultImages.mockResolvedValue([{ id: 'img-1', label: 'Alpha', filename: 'a.png', source: 'upload', size_bytes: 10 }])
    WailsApp.GetVaultStats.mockResolvedValue({ count: 1, total_bytes: 10 })

    render(<MediaVault />)
    await screen.findByText('Alpha')
    const input = screen.getByLabelText('search…')
    fireEvent.change(input, { target: { value: 'zzz' } })
    expect(screen.queryByText('Alpha')).toBeNull()

    fireEvent.click(screen.getByRole('button', { name: 'Clear search' }))
    expect(input).toHaveValue('')
    expect(screen.getByText('Alpha')).toBeInTheDocument()
  })

  it('ImageDetailModal labels its close button and keeps modal open when Escape cancels rename', async () => {
    const onClose = vi.fn()
    render(<ImageDetailModal image={{ id: 'img-1', label: 'Photo', filename: 'p.png', source: 'upload' }} onClose={onClose} onDelete={vi.fn()} />)
    expect(screen.getByRole('button', { name: 'Close' })).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: /Rename/ }))
    const renameInput = screen.getByPlaceholderText('Label…')
    fireEvent.keyDown(renameInput, { key: 'Escape' })
    expect(onClose).not.toHaveBeenCalled()
    expect(screen.queryByPlaceholderText('Label…')).toBeNull()

    // Pressing Escape again now closes the modal.
    fireEvent.keyDown(window, { key: 'Escape' })
    expect(onClose).toHaveBeenCalledTimes(1)
  })
})
