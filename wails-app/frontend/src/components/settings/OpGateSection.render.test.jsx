// @vitest-environment jsdom
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import '@testing-library/jest-dom/vitest'
import { render, screen, fireEvent, waitFor, cleanup } from '@testing-library/react'
import i18n from '../../i18n.js'
import OpGateSection from './OpGateSection.jsx'

const App = {}
beforeEach(async () => {
  await i18n.changeLanguage('en')
  for (const k of ['OpGateList', 'OpGateSet']) App[k] = vi.fn()
  window.go = { main: { App } }
})
afterEach(() => { cleanup(); delete window.go })

const ALL_ON = JSON.stringify({
  gates: [
    { name: 'coder', description: 'Coder mode and sessions', enabled: true },
    { name: 'doomsday', description: 'Open-ended mode', enabled: true },
  ],
  disabled: [],
})

const ONE_OFF = JSON.stringify({
  gates: [
    { name: 'coder', description: 'Coder mode and sessions', enabled: true },
    { name: 'doomsday', description: 'Open-ended mode', enabled: false },
  ],
  disabled: ['doomsday'],
})

describe('OpGateSection', () => {
  it('renders all gates checked by default with no warning', async () => {
    App.OpGateList.mockResolvedValueOnce(ALL_ON)
    render(<OpGateSection />)
    const doomsdayBox = await screen.findByLabelText('doomsday')
    expect(doomsdayBox).toBeChecked()
    expect(screen.getByLabelText('coder')).toBeChecked()
    expect(screen.queryByTestId('opgate-disabled-warning')).toBeNull()
  })

  it('toggles a gate off and shows the disabled warning', async () => {
    App.OpGateList.mockResolvedValueOnce(ALL_ON)
    App.OpGateSet.mockResolvedValueOnce(ONE_OFF)
    render(<OpGateSection />)
    const doomsdayBox = await screen.findByLabelText('doomsday')
    fireEvent.click(doomsdayBox)
    await waitFor(() => expect(App.OpGateSet).toHaveBeenCalledWith('doomsday', false))
    const warning = await screen.findByTestId('opgate-disabled-warning')
    expect(warning.textContent).toContain('doomsday')
    expect(screen.getByLabelText('doomsday')).not.toBeChecked()
  })

  it('shows save error when toggling fails', async () => {
    App.OpGateList.mockResolvedValueOnce(ALL_ON)
    App.OpGateSet.mockRejectedValueOnce(new Error('only the operator can change operator gates'))
    render(<OpGateSection />)
    const doomsdayBox = await screen.findByLabelText('doomsday')
    fireEvent.click(doomsdayBox)
    const err = await screen.findByTestId('opgate-error')
    expect(err.textContent).toContain('only the operator')
  })
})
