// @vitest-environment jsdom
import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { describe, it, expect, vi, beforeEach } from 'vitest'
import DesktopControlStatus from './DesktopControlStatus.jsx'
import { MissionDesktopApps, useMissionDesktop } from './chat/MissionDesktopApps.jsx'
import { api } from '../services/api.js'
import '../i18n.js'

vi.mock('../services/api.js', () => ({
  api: {
    getDesktopControl: vi.fn(), stopDesktopControl: vi.fn(), resumeDesktopControl: vi.fn(),
    listDesktopApps: vi.fn(), setMissionDesktopApps: vi.fn(), getChatMissionToggle: vi.fn(),
  },
}))

function Picker({ conversationId, onHook }) {
  const desktop = useMissionDesktop(conversationId, true)
  onHook?.(desktop)
  return <MissionDesktopApps desktop={desktop} locked={false} />
}

describe('desktop control', () => {
  beforeEach(() => { vi.clearAllMocks() })

  it('shows nothing without a helper', async () => {
    api.getDesktopControl.mockResolvedValue({ installed: false })
    const { container } = render(<DesktopControlStatus />)
    await waitFor(() => expect(api.getDesktopControl).toHaveBeenCalled())
    expect(container.innerHTML).toBe('')
  })

  it('says who uses the desktop and stops it', async () => {
    api.getDesktopControl.mockResolvedValue({ installed: true, running: true, holder: 'mission:c1', stopKey: 'on' })
    api.stopDesktopControl.mockResolvedValue({ ok: true })
    render(<DesktopControlStatus />)
    fireEvent.click(await screen.findByRole('button', { name: 'Stop desktop control' }))
    await waitFor(() => expect(api.stopDesktopControl).toHaveBeenCalled())
  })

  it('keeps the apps of a chat that does not exist yet and sends them when it is made', async () => {
    api.listDesktopApps.mockResolvedValue({ apps: [{ name: 'Notes', access: 'ask' }, { name: 'Terminal', access: 'closed' }] })
    api.setMissionDesktopApps.mockResolvedValue({ refused: [] })
    let hook
    render(<Picker conversationId="" onHook={h => { hook = h }} />)
    fireEvent.click(screen.getByRole('button', { name: /Desktop apps/ }))
    fireEvent.click(await screen.findByRole('checkbox', { name: 'Notes' }))
    expect(screen.queryByRole('checkbox', { name: 'Terminal' })).toBeNull()
    expect(api.setMissionDesktopApps).not.toHaveBeenCalled()
    await hook.apply('c9')
    expect(api.setMissionDesktopApps).toHaveBeenCalledWith('c9', ['Notes'])
  })
})
