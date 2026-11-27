/** Settings → Reading → Offline storage (specs/024 contracts/cache.md "UI"). */
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ReadingSettingsSection } from '@/components/reading-settings-section'
import { PreferencesContext } from '@/context/preferences-context'

vi.mock('@/lib/mail-cache/db', async () => {
  const actual = await vi.importActual<typeof import('@/lib/mail-cache/db')>('@/lib/mail-cache/db')
  return { ...actual, keepsMail: vi.fn(), setKeepsMail: vi.fn() }
})

vi.mock('@/lib/mail-cache/store', async () => {
  const actual = await vi.importActual<typeof import('@/lib/mail-cache/store')>('@/lib/mail-cache/store')
  return { ...actual, cacheSize: vi.fn(), emptyCache: vi.fn() }
})

import { keepsMail, setKeepsMail } from '@/lib/mail-cache/db'
import { cacheSize, emptyCache } from '@/lib/mail-cache/store'

function renderSection() {
  render(
    <PreferencesContext value={{ preferences: {}, setPreference: vi.fn(), resetLayout: vi.fn(), setFolderOrder: vi.fn(), setNotifyFolders: vi.fn() }}>
      <ReadingSettingsSection />
    </PreferencesContext>,
  )
}

const keepSwitch = () => screen.getByRole('switch', { name: 'Keep mail on this device' })

beforeEach(() => {
  vi.mocked(keepsMail).mockReset().mockReturnValue(true)
  vi.mocked(setKeepsMail).mockReset().mockResolvedValue(undefined)
  vi.mocked(cacheSize).mockReset().mockResolvedValue(2048)
  vi.mocked(emptyCache).mockReset().mockResolvedValue(undefined)
})

describe('Offline storage', () => {
  it('describes itself, and shows the switch on, the size and Empty', async () => {
    renderSection()
    expect(screen.getByRole('group', { name: 'Offline storage' })).toHaveAccessibleDescription(
      'Mail kept on this device so it opens faster. Removed when you sign out.',
    )
    expect(keepSwitch()).toBeChecked()
    expect(await screen.findByText(/KB$/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Empty' })).toBeEnabled()
  })

  it('Empty empties with no confirm and shows the new size', async () => {
    const user = userEvent.setup()
    renderSection()
    await screen.findByText(/KB$/)
    vi.mocked(cacheSize).mockResolvedValue(0)
    await user.click(screen.getByRole('button', { name: 'Empty' }))
    expect(emptyCache).toHaveBeenCalledTimes(1)
    await waitFor(() => expect(screen.getByRole('button', { name: 'Empty' })).toBeDisabled())
  })

  it('turning it off hides the size and Empty; on brings them back', async () => {
    const user = userEvent.setup()
    renderSection()
    await screen.findByText(/KB$/)

    vi.mocked(cacheSize).mockResolvedValue(0)
    await user.click(keepSwitch())
    expect(setKeepsMail).toHaveBeenLastCalledWith(false)
    expect(keepSwitch()).not.toBeChecked()
    expect(screen.queryByRole('button', { name: 'Empty' })).not.toBeInTheDocument()
    expect(screen.queryByText(/KB$/)).not.toBeInTheDocument()

    await user.click(keepSwitch())
    expect(setKeepsMail).toHaveBeenLastCalledWith(true)
    expect(await screen.findByRole('button', { name: 'Empty' })).toBeInTheDocument()
  })

  it('turning it off removes the offline sign-in record', async () => {
    const user = userEvent.setup()
    localStorage.setItem(
      'imapio-offline-session',
      JSON.stringify({ userId: 'u1', isAdministrator: false, twoFactorEnabled: false, lastAnswerAt: '2026-11-20T10:00:00.000Z' }),
    )
    renderSection()
    await screen.findByText(/KB$/)
    await user.click(keepSwitch())
    expect(localStorage.getItem('imapio-offline-session')).toBeNull()
  })

  it('opens off on a device that turned it off', () => {
    vi.mocked(keepsMail).mockReturnValue(false)
    renderSection()
    expect(keepSwitch()).not.toBeChecked()
    expect(screen.queryByRole('button', { name: 'Empty' })).not.toBeInTheDocument()
  })
})
