/** An account's Junk page: each choice saves at once. */
import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { JunkSettings } from '@eigenpost/api/types'
import { JunkSettingsSection } from '@/components/junk-settings-section'
import { ApiError, getJunkSettings, putJunkSettings } from '@/lib/api'
import { renderSettings } from '@/test-utils/settings'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return { ...actual, getJunkSettings: vi.fn(), putJunkSettings: vi.fn() }
})

function settings(overrides: Partial<JunkSettings> = {}): JunkSettings {
  return { filter: 'normal', keepRefused: false, keepRejects: false, ...overrides }
}

/** Off either way a control here is turned off: natively, or kept focusable with `aria-disabled`. */
function isOff(element: HTMLElement): boolean {
  return element.hasAttribute('disabled') || element.getAttribute('aria-disabled') === 'true'
}

/** The filter's choices are segments: pressed buttons in a group named by the question. */
async function findChoices(): Promise<HTMLElement[]> {
  const group = await screen.findByRole('group', { name: 'How strict is the junk filter?' })
  return within(group).getAllByRole('button')
}

function choice(name: string): HTMLElement {
  return within(screen.getByRole('group', { name: 'How strict is the junk filter?' })).getByRole('button', { name })
}

beforeEach(() => {
  vi.mocked(getJunkSettings).mockReset()
  vi.mocked(putJunkSettings).mockReset()
})

describe('JunkSettingsSection', () => {
  it("offers three choices with the account's stored one picked", async () => {
    vi.mocked(getJunkSettings).mockResolvedValue(settings({ filter: 'strict' }))
    renderSettings(<JunkSettingsSection accountId="acct-2" />)

    expect(await findChoices()).toHaveLength(3)
    expect(choice('Off')).toHaveAttribute('aria-pressed', 'false')
    expect(choice('Normal')).toHaveAttribute('aria-pressed', 'false')
    expect(choice('Strict')).toHaveAttribute('aria-pressed', 'true')
    expect(screen.getByText('Mail that is probably junk is refused')).toBeInTheDocument()
    expect(getJunkSettings).toHaveBeenCalledWith('acct-2')
    expect(screen.queryByRole('button', { name: 'Save' })).not.toBeInTheDocument()
  })

  it('saves a choice at once', async () => {
    vi.mocked(getJunkSettings).mockResolvedValue(settings())
    vi.mocked(putJunkSettings).mockResolvedValue(undefined)
    renderSettings(<JunkSettingsSection accountId="acct-1" />)

    await findChoices()
    fireEvent.click(choice('Strict'))

    await waitFor(() => expect(putJunkSettings).toHaveBeenCalledWith('acct-1', { filter: 'strict', keepRefused: false, keepRejects: false }))
    expect(choice('Strict')).toHaveAttribute('aria-pressed', 'true')
  })

  it('disables Never empty Refused, with the reason, while no copies are kept', async () => {
    vi.mocked(getJunkSettings).mockResolvedValue(settings())
    vi.mocked(putJunkSettings).mockResolvedValue(undefined)
    renderSettings(<JunkSettingsSection accountId="acct-1" />)

    const keepCopy = await screen.findByRole('switch', { name: 'Keep a copy of refused mail' })
    const neverEmpty = screen.getByRole('switch', { name: 'Never empty Refused' })
    expect(neverEmpty).toHaveAttribute('aria-disabled', 'true')
    expect(screen.getByText('No copies are kept')).toBeInTheDocument()
    fireEvent.click(neverEmpty)
    expect(putJunkSettings).not.toHaveBeenCalled()

    fireEvent.click(keepCopy)
    await waitFor(() => expect(isOff(screen.getByRole('switch', { name: 'Never empty Refused' }))).toBe(false))
    expect(screen.queryByText('No copies are kept')).not.toBeInTheDocument()
  })

  it('sends Never empty as off once copies stop being kept', async () => {
    vi.mocked(getJunkSettings).mockResolvedValue(settings({ keepRefused: true, keepRejects: true }))
    vi.mocked(putJunkSettings).mockResolvedValue(undefined)
    renderSettings(<JunkSettingsSection accountId="acct-1" />)

    fireEvent.click(await screen.findByRole('switch', { name: 'Keep a copy of refused mail' }))

    await waitFor(() => expect(putJunkSettings).toHaveBeenCalledWith('acct-1', { filter: 'normal', keepRefused: false, keepRejects: false }))
    expect(screen.getByRole('switch', { name: 'Never empty Refused' })).not.toBeChecked()
  })

  it('puts a refused save back and says why', async () => {
    vi.mocked(getJunkSettings).mockResolvedValue(settings())
    vi.mocked(putJunkSettings).mockRejectedValue(new Error('boom'))
    renderSettings(<JunkSettingsSection accountId="acct-1" />)

    await findChoices()
    fireEvent.click(choice('Off'))

    expect(await screen.findByText('Junk settings not saved')).toBeInTheDocument()
    await waitFor(() => expect(choice('Normal')).toHaveAttribute('aria-pressed', 'true'))
  })

  it('stays, disabled with the reason, off the bundled server', async () => {
    vi.mocked(getJunkSettings).mockRejectedValue(new ApiError({ status: 409, code: 'needs_bundled_server', message: 'needs the bundled server' }))
    renderSettings(<JunkSettingsSection accountId="acct-1" />)

    expect(await screen.findByText('Not available on this server')).toBeInTheDocument()
    for (const button of await findChoices()) {
      expect(button).toBeDisabled()
      expect(button).toHaveAttribute('aria-pressed', 'false')
    }
    expect(isOff(screen.getByRole('switch', { name: 'Keep a copy of refused mail' }))).toBe(true)
    fireEvent.click(screen.getByRole('switch', { name: 'Keep a copy of refused mail' }))
    expect(putJunkSettings).not.toHaveBeenCalled()
  })
})
