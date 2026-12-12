/**
 * Rendering a Settings page in a test: every row reads the address (a `#` opens the page at it),
 * and saves report through the bottom message, so a page needs a router and the notice host.
 */
import { render, type RenderResult } from '@testing-library/react'
import type { ReactElement, ReactNode } from 'react'
import { MemoryRouter, useLocation } from 'react-router'
import { vi } from 'vitest'
import { NotifyProvider } from '@eigenpost/ui/components/notice-host'
import type { TrustedSender } from '@eigenpost/api/types'
import { PreferencesContext, type PreferencesValue } from '@/context/preferences-context'
import { TrustedSendersContext, type TrustedSendersValue } from '@/context/trusted-senders-context'
import type { Preferences } from '@/lib/preferences'

export interface SettingsRenderOptions {
  /** The address the page opens at. */
  at?: string
}

/** The page at `at`, with where the router is now in `data-testid="location"`, for tests that
 *  follow a link or a navigation. */
export function renderSettings(ui: ReactElement, { at = '/settings' }: SettingsRenderOptions = {}): RenderResult {
  const LocationProbe = () => {
    const { pathname, hash } = useLocation()
    return <div data-testid="location">{pathname + hash}</div>
  }
  const wrapper = ({ children }: { children: ReactNode }) => (
    <NotifyProvider>
      <MemoryRouter initialEntries={[at]}>
        {children}
        <LocationProbe />
      </MemoryRouter>
    </NotifyProvider>
  )
  return render(ui, { wrapper })
}

/** Preferences whose setters are spies, so a test reads what a choice stored. */
export function fakePreferences(preferences: Preferences = {}): PreferencesValue {
  return { preferences, setPreference: vi.fn(), resetLayout: vi.fn(), setFolderOrder: vi.fn(), setNotifyFolders: vi.fn() }
}

/** A trusted-senders list already loaded, so a page holding it asks nothing of the server. */
export function fakeTrustedSenders(senders: TrustedSender[] = []): TrustedSendersValue {
  return {
    state: { status: 'ready', senders },
    load: vi.fn(),
    reload: vi.fn(),
    trust: vi.fn().mockResolvedValue(undefined),
    untrust: vi.fn().mockResolvedValue(undefined),
  }
}

/** A page that reads the preferences (and, on Reading, the trusted senders). */
export function renderWithPreferences(
  ui: ReactElement,
  preferences: Preferences = {},
  options: SettingsRenderOptions & { trustedSenders?: TrustedSendersValue } = {},
): PreferencesValue {
  const value = fakePreferences(preferences)
  renderSettings(
    <PreferencesContext value={value}>
      <TrustedSendersContext value={options.trustedSenders ?? fakeTrustedSenders()}>{ui}</TrustedSendersContext>
    </PreferencesContext>,
    options,
  )
  return value
}
