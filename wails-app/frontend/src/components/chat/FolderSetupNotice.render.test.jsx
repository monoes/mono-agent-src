// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import i18n from '../../i18n'
import { api } from '../../services/api.js'
import { FolderSetupNotice } from './FolderSetupNotice.jsx'

vi.mock('../../services/api.js', () => ({ api: { coderFolderAdded: vi.fn() } }))

const record = {
  folder: '/w/app', at: '2026-11-28T10:00:00Z', target: 'claude',
  added: ['.mcp.json', '.monomind/', 'CLAUDE.md'], inside: ['.claude/settings.json', '.claude/helpers/a.cjs'],
  git: true, hidden: true, exclude: '/w/app/.git/info/exclude', shared: false, gitignore: 'moved',
}

afterEach(async () => { cleanup(); localStorage.clear(); vi.clearAllMocks(); await i18n.changeLanguage('en') })

describe('FolderSetupNotice', () => {
  it('lists the files, what they change and where they are hidden, until dismissed', async () => {
    api.coderFolderAdded.mockResolvedValue(record)
    const { unmount } = render(<FolderSetupNotice cwd="/w/app" conversationId="c1" />)
    const notice = await screen.findByTestId('folder-setup-notice')
    expect(api.coderFolderAdded).toHaveBeenCalledWith('/w/app')
    for (const text of ['MonoAgent added files to your folder', '.mcp.json', '.monomind/', 'CLAUDE.md', '2 new items inside .claude/',
      '.claude/settings.json', 'change how Claude Code behaves in this folder', '/w/app/.git/info/exclude', 'Your .gitignore is as it was']) {
      expect(notice.textContent).toContain(text)
    }
    expect(notice.textContent).not.toContain('work trees')
    fireEvent.click(screen.getByRole('button', { name: 'Got it' }))
    expect(screen.queryByTestId('folder-setup-notice')).toBeNull()
    unmount()

    // dismissed stays dismissed, until more is added
    const again = render(<FolderSetupNotice cwd="/w/app" />)
    await waitFor(() => expect(api.coderFolderAdded).toHaveBeenCalledTimes(2))
    expect(screen.queryByTestId('folder-setup-notice')).toBeNull()
    again.unmount()
    api.coderFolderAdded.mockResolvedValue({ ...record, at: '2026-11-29T10:00:00Z' })
    render(<FolderSetupNotice cwd="/w/app" />)
    expect(await screen.findByTestId('folder-setup-notice')).toBeTruthy()
  })

  it('says when nothing hides them, and shows a changed .gitignore', async () => {
    api.coderFolderAdded.mockResolvedValue({ ...record, target: 'codex', git: false, hidden: false, exclude: '', gitignore: 'changed' })
    render(<FolderSetupNotice cwd="/w/app" />)
    const notice = await screen.findByTestId('folder-setup-notice')
    expect(notice.textContent).toContain('how coding agents behave')
    expect(notice.textContent).toContain('not a git repository')
    expect(notice.textContent).toContain('left as it is. Check it.')
    expect(notice.textContent).not.toContain('Git does not show them')
  })

  it('speaks Spanish, and names the shared work trees', async () => {
    await i18n.changeLanguage('es')
    api.coderFolderAdded.mockResolvedValue({ ...record, shared: true })
    render(<FolderSetupNotice cwd="/w/app" />)
    const notice = await screen.findByTestId('folder-setup-notice')
    expect(notice.textContent).toContain('MonoAgent añadió archivos a tu carpeta')
    expect(notice.textContent).toContain('cambian el comportamiento de Claude Code')
    expect(notice.textContent).toContain('árboles de trabajo')
  })

  it('shows nothing when nothing was added or it cannot be read', async () => {
    api.coderFolderAdded.mockResolvedValueOnce({ folder: '/w/app', at: '', added: [], inside: [] }).mockRejectedValueOnce(new Error('no'))
    render(<><FolderSetupNotice cwd="/w/app" /><FolderSetupNotice cwd="/w/other" /></>)
    await waitFor(() => expect(api.coderFolderAdded).toHaveBeenCalledTimes(2))
    expect(screen.queryByTestId('folder-setup-notice')).toBeNull()
  })
})
