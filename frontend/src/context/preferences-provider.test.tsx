/**
 * `PreferencesProvider` (specs/020 research R2, data-model.md "Local copy"): the server's
 * document after sign-in, owner-tagged pending changes, background saves and their retries,
 * and the attributes on <html>.
 */
import { act, render, screen } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { AppConnectionContext, type AppConnectionValue } from '@/context/connection-context'
import { usePreferences } from '@/context/preferences-context'
import { PreferencesProvider } from '@/context/preferences-provider'
import { SessionContext, type SessionContextValue, type SessionState } from '@/context/session-context'
import { ApiError } from '@/lib/api'
import { LOCAL_KEY, type LocalCopy, type Preferences } from '@/lib/preferences'
import indexHtml from '../../index.html?raw'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return { ...actual, getPreferences: vi.fn(), patchPreferences: vi.fn() }
})

import { getPreferences, patchPreferences } from '@/lib/api'

const mockedGet = vi.mocked(getPreferences)
const mockedPatch = vi.mocked(patchPreferences)

function sessionValue(session: SessionState): SessionContextValue {
  return {
    session,
    activeAccountId: null,
    setAuthenticated: vi.fn(),
    setTwoFactorPending: vi.fn(),
    setUnauthenticated: vi.fn(),
    setActiveAccountId: vi.fn(),
    setTwoFactorEnabled: vi.fn(),
  }
}

const signedIn = (userId = 'user-1'): SessionState => ({
  status: 'authenticated',
  userId,
  isAdministrator: false,
  twoFactorEnabled: false,
})
const signedOut: SessionState = { status: 'unauthenticated' }

interface Conditions {
  session?: SessionState
  offline?: boolean
  imapioDown?: boolean
}

function connectionValue({ offline = false, imapioDown = false }: Conditions): AppConnectionValue {
  return { offline, imapioDown, mailDown: false, setImapioDown: vi.fn(), setMailDown: vi.fn() }
}

/** Shows the merged preferences and offers a few changes. */
function Probe() {
  const { preferences, setPreference, resetLayout } = usePreferences()
  return (
    <>
      <output data-testid="prefs">{JSON.stringify(preferences)}</output>
      <button type="button" onClick={() => setPreference('clock', '24h')}>
        clock 24h
      </button>
      <button type="button" onClick={() => setPreference('density', 'compact')}>
        compact
      </button>
      <button type="button" onClick={resetLayout}>
        reset layout
      </button>
    </>
  )
}

function tree(conditions: Conditions, children: ReactNode = <Probe />) {
  return (
    <SessionContext value={sessionValue(conditions.session ?? signedIn())}>
      <AppConnectionContext value={connectionValue(conditions)}>
        <PreferencesProvider>{children}</PreferencesProvider>
      </AppConnectionContext>
    </SessionContext>
  )
}

function renderProvider(conditions: Conditions = {}) {
  const view = render(tree(conditions))
  return { ...view, update: (next: Conditions) => view.rerender(tree(next)) }
}

function shown(): Preferences {
  return JSON.parse(screen.getByTestId('prefs').textContent ?? '{}') as Preferences
}

function stored(): LocalCopy {
  return JSON.parse(window.localStorage.getItem(LOCAL_KEY) ?? 'null') as LocalCopy
}

function storeCopy(copy: LocalCopy) {
  window.localStorage.setItem(LOCAL_KEY, JSON.stringify(copy))
}

function reply(preferences: Record<string, unknown>) {
  return { preferences, updatedAt: '2026-10-24T10:00:00Z' }
}

/** Lets resolved requests and the effects they cause run. */
async function settle() {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(0)
  })
}

async function advance(ms: number) {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(ms)
  })
}

async function click(name: string) {
  await act(async () => {
    screen.getByRole('button', { name }).click()
    await vi.advanceTimersByTimeAsync(0)
  })
}

const root = document.documentElement

beforeEach(() => {
  vi.useFakeTimers()
  window.localStorage.clear()
  mockedGet.mockReset()
  mockedPatch.mockReset()
  vi.spyOn(console, 'warn').mockImplementation(() => {})
})

afterEach(() => {
  vi.useRealTimers()
  vi.restoreAllMocks()
  window.localStorage.clear()
  root.classList.remove('dark')
  for (const key of ['density', 'textSize', 'contrast', 'motion']) delete root.dataset[key]
})

describe('PreferencesProvider at sign-in', () => {
  it("replaces the device's copy with the server's document", async () => {
    storeCopy({ prefs: { theme: 'light', clock: '12h' }, pending: {}, owner: 'user-1' })
    mockedGet.mockResolvedValue(reply({ theme: 'dark' }))

    renderProvider()
    expect(shown()).toEqual({ theme: 'light', clock: '12h' })
    await settle()

    expect(shown()).toEqual({ theme: 'dark' })
    expect(stored()).toEqual({ prefs: { theme: 'dark' }, pending: {}, owner: 'user-1' })
    expect(mockedPatch).not.toHaveBeenCalled()
  })

  it("keeps the user's own pending changes over the server and saves them", async () => {
    storeCopy({ prefs: {}, pending: { theme: 'light' }, owner: 'user-1' })
    mockedGet.mockResolvedValue(reply({ theme: 'dark', clock: '24h' }))
    mockedPatch.mockResolvedValue(reply({ theme: 'light', clock: '24h' }))

    renderProvider()
    await settle()

    expect(mockedPatch).toHaveBeenCalledTimes(1)
    expect(mockedPatch).toHaveBeenCalledWith({ theme: 'light' })
    expect(shown()).toEqual({ theme: 'light', clock: '24h' })
    expect(stored().pending).toEqual({})
  })

  it('lets signed-out pending changes fill only fields the server lacks', async () => {
    storeCopy({ prefs: {}, pending: { theme: 'light', density: 'compact' }, owner: null })
    mockedGet.mockResolvedValue(reply({ theme: 'dark' }))
    mockedPatch.mockResolvedValue(reply({ theme: 'dark', density: 'compact' }))

    renderProvider()
    await settle()

    expect(mockedPatch).toHaveBeenCalledTimes(1)
    expect(mockedPatch).toHaveBeenCalledWith({ density: 'compact' })
    expect(shown()).toEqual({ theme: 'dark', density: 'compact' })
    expect(stored().owner).toBe('user-1')
  })

  it("drops another user's pending changes", async () => {
    storeCopy({ prefs: { theme: 'light' }, pending: { density: 'compact' }, owner: 'user-2' })
    mockedGet.mockResolvedValue(reply({}))

    renderProvider()
    await settle()

    expect(shown()).toEqual({})
    expect(stored()).toEqual({ prefs: {}, pending: {}, owner: 'user-1' })
    expect(mockedPatch).not.toHaveBeenCalled()
  })

  it('retries a failed load after 5 s', async () => {
    mockedGet.mockRejectedValueOnce(new TypeError('Failed to fetch')).mockResolvedValue(reply({ theme: 'dark' }))

    renderProvider()
    await settle()
    expect(mockedGet).toHaveBeenCalledTimes(1)

    await advance(4_999)
    expect(mockedGet).toHaveBeenCalledTimes(1)
    await advance(1)
    expect(mockedGet).toHaveBeenCalledTimes(2)
    expect(shown()).toEqual({ theme: 'dark' })
  })

  it('makes no request signed out', async () => {
    renderProvider({ session: signedOut })
    await click('clock 24h')

    expect(mockedGet).not.toHaveBeenCalled()
    expect(mockedPatch).not.toHaveBeenCalled()
    expect(stored()).toEqual({ prefs: {}, pending: { clock: '24h' }, owner: null })
  })
})

describe('PreferencesProvider saving', () => {
  it('applies a change at once and saves it in the background', async () => {
    mockedGet.mockResolvedValue(reply({ theme: 'dark' }))
    let resolvePatch: (value: ReturnType<typeof reply>) => void = () => {}
    mockedPatch.mockImplementation(
      () =>
        new Promise((resolve) => {
          resolvePatch = resolve
        }),
    )

    renderProvider()
    await settle()
    await click('clock 24h')

    expect(shown()).toEqual({ theme: 'dark', clock: '24h' })
    expect(mockedPatch).toHaveBeenCalledWith({ clock: '24h' })
    expect(stored().pending).toEqual({ clock: '24h' })

    await act(async () => {
      resolvePatch(reply({ theme: 'dark', clock: '24h' }))
      await vi.advanceTimersByTimeAsync(0)
    })
    expect(stored()).toEqual({ prefs: { theme: 'dark', clock: '24h' }, pending: {}, owner: 'user-1' })
  })

  it('sends Reset layout as nulls', async () => {
    mockedGet.mockResolvedValue(reply({ sidebarWidth: 300, listWidth: 500 }))
    mockedPatch.mockResolvedValue(reply({}))

    renderProvider()
    await settle()
    await click('reset layout')

    expect(mockedPatch).toHaveBeenCalledWith({ sidebarWidth: null, listWidth: null })
    expect(shown()).toEqual({})
  })

  it('retries a failed save after 5 s, 15 s, 60 s, then every 60 s', async () => {
    mockedGet.mockResolvedValue(reply({}))
    mockedPatch.mockRejectedValue(new TypeError('Failed to fetch'))

    renderProvider()
    await settle()
    await click('clock 24h')
    expect(mockedPatch).toHaveBeenCalledTimes(1)

    for (const [delay, calls] of [
      [5_000, 2],
      [15_000, 3],
      [60_000, 4],
      [60_000, 5],
    ] as const) {
      await advance(delay - 1)
      expect(mockedPatch).toHaveBeenCalledTimes(calls - 1)
      await advance(1)
      expect(mockedPatch).toHaveBeenCalledTimes(calls)
    }
    expect(shown()).toEqual({ clock: '24h' })
    expect(stored().pending).toEqual({ clock: '24h' })
  })

  it('keeps retrying on schedule while Imapio is down', async () => {
    mockedGet.mockResolvedValue(reply({}))
    mockedPatch.mockRejectedValue(new ApiError({ status: 502, code: undefined, message: 'down' }))

    renderProvider({ imapioDown: true })
    await settle()
    await click('clock 24h')
    expect(mockedPatch).toHaveBeenCalledTimes(1)

    await advance(5_000)
    expect(mockedPatch).toHaveBeenCalledTimes(2)
    await advance(15_000)
    expect(mockedPatch).toHaveBeenCalledTimes(3)
  })

  it('retries at once when Imapio is back', async () => {
    mockedGet.mockResolvedValue(reply({}))
    mockedPatch.mockRejectedValueOnce(new TypeError('Failed to fetch')).mockResolvedValue(reply({ clock: '24h' }))

    const { update } = renderProvider({ imapioDown: true })
    await settle()
    await click('clock 24h')
    expect(mockedPatch).toHaveBeenCalledTimes(1)

    update({ imapioDown: false })
    await settle()

    expect(mockedPatch).toHaveBeenCalledTimes(2)
    expect(stored().pending).toEqual({})
  })

  it('waits while offline and sends at once when the browser is back online', async () => {
    mockedGet.mockResolvedValue(reply({}))
    mockedPatch.mockRejectedValueOnce(new TypeError('Failed to fetch')).mockResolvedValue(reply({ clock: '24h', density: 'compact' }))

    const { update } = renderProvider()
    await settle()
    await click('clock 24h')
    expect(mockedPatch).toHaveBeenCalledTimes(1)

    update({ offline: true })
    await settle()
    await click('compact')
    await advance(120_000)
    expect(mockedPatch).toHaveBeenCalledTimes(1)
    expect(shown()).toEqual({ clock: '24h', density: 'compact' })

    update({ offline: false })
    await settle()
    expect(mockedPatch).toHaveBeenCalledTimes(2)
    expect(mockedPatch).toHaveBeenLastCalledWith({ clock: '24h', density: 'compact' })
    expect(stored().pending).toEqual({})
  })

  it('does not load while offline, and loads when online returns', async () => {
    mockedGet.mockResolvedValue(reply({ theme: 'dark' }))

    const { update } = renderProvider({ offline: true })
    await advance(60_000)
    expect(mockedGet).not.toHaveBeenCalled()

    update({ offline: false })
    await settle()
    expect(mockedGet).toHaveBeenCalledTimes(1)
    expect(shown()).toEqual({ theme: 'dark' })
  })

  it('drops the sent fields on a 400 and does not retry them', async () => {
    mockedGet.mockResolvedValue(reply({ theme: 'dark' }))
    mockedPatch.mockRejectedValue(new ApiError({ status: 400, code: 'invalid_request', message: 'clock' }))

    renderProvider()
    await settle()
    await click('clock 24h')
    expect(mockedPatch).toHaveBeenCalledTimes(1)

    expect(stored().pending).toEqual({})
    expect(shown()).toEqual({ theme: 'dark' })
    await advance(120_000)
    expect(mockedPatch).toHaveBeenCalledTimes(1)
  })
})

describe('PreferencesProvider attributes on <html>', () => {
  it('applies theme, density, text size, contrast and motion from the copy', () => {
    storeCopy({
      prefs: { theme: 'dark', density: 'compact', textSize: 'large' },
      pending: { contrast: 'high', reduceMotion: 'always' },
      owner: null,
    })

    renderProvider({ session: signedOut })

    expect(root).toHaveClass('dark')
    expect(root).toHaveAttribute('data-density', 'compact')
    expect(root).toHaveAttribute('data-text-size', 'large')
    expect(root).toHaveAttribute('data-contrast', 'high')
    expect(root).toHaveAttribute('data-motion', 'always')
  })

  it('applies the defaults with no copy', () => {
    renderProvider({ session: signedOut })

    expect(root).not.toHaveClass('dark')
    expect(root).toHaveAttribute('data-density', 'comfortable')
    expect(root).toHaveAttribute('data-text-size', 'default')
    expect(root).toHaveAttribute('data-contrast', 'standard')
    expect(root).toHaveAttribute('data-motion', 'system')
  })

  it('follows a change at once', async () => {
    renderProvider({ session: signedOut })
    await click('compact')
    expect(root).toHaveAttribute('data-density', 'compact')
  })
})

describe('index.html pre-paint script', () => {
  /** Runs the inline script of index.html against the current localStorage. In the
   * test's own realm: jsdom's script realm doesn't see the `matchMedia` stub. */
  function runPrePaint() {
    const match = /<script>([\s\S]*?)<\/script>/.exec(indexHtml)
    if (match === null) throw new Error('no inline script in index.html')
    const prePaint = new Function(match[1]) as () => void
    prePaint()
  }

  it('sets the theme class and attributes from the copy, pending over prefs', () => {
    storeCopy({
      prefs: { theme: 'light', density: 'comfortable', textSize: 'small' },
      pending: { theme: 'dark', density: 'compact', contrast: 'high', reduceMotion: 'always' },
      owner: null,
    })

    runPrePaint()

    expect(root).toHaveClass('dark')
    expect(root).toHaveAttribute('data-density', 'compact')
    expect(root).toHaveAttribute('data-text-size', 'small')
    expect(root).toHaveAttribute('data-contrast', 'high')
    expect(root).toHaveAttribute('data-motion', 'always')
  })

  it('falls back to the defaults for an unreadable copy', () => {
    window.localStorage.setItem(LOCAL_KEY, '{nope')
    root.classList.add('dark')

    runPrePaint()

    expect(root).not.toHaveClass('dark')
    expect(root).toHaveAttribute('data-density', 'comfortable')
    expect(root).toHaveAttribute('data-text-size', 'default')
    expect(root).toHaveAttribute('data-contrast', 'standard')
    expect(root).toHaveAttribute('data-motion', 'system')
  })

  it('reads the old theme key when the copy has no theme', () => {
    window.localStorage.setItem('imapio-theme', 'dark')

    runPrePaint()

    expect(root).toHaveClass('dark')
  })
})
