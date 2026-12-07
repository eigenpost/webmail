/** Install app in the account menu: only while the browser offers it, never when installed. */
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter } from 'react-router'
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { NavUser } from '@/components/nav-user'
import { SidebarProvider } from '@eigenpost/ui/components/sidebar'
import { listenForInstallPrompt } from '@/lib/install-prompt'

vi.mock('@/hooks/use-accounts', () => ({ useAccounts: vi.fn() }))
vi.mock('@/hooks/use-session', () => ({ useSession: vi.fn() }))

import { useAccounts } from '@/hooks/use-accounts'
import { useSession } from '@/hooks/use-session'

function renderNavUser() {
  return render(
    <SidebarProvider>
      <MemoryRouter>
        <NavUser />
      </MemoryRouter>
    </SidebarProvider>,
  )
}

function openMenu() {
  fireEvent.click(screen.getByRole('button', { name: /alice/i }))
}

const installItem = () => screen.queryByRole('menuitem', { name: 'Install app' })

/** The browser's install offer, as Chromium fires it. */
function offerInstall() {
  const prompt = vi.fn(() => Promise.resolve())
  const event = Object.assign(new Event('beforeinstallprompt', { cancelable: true }), {
    prompt,
    userChoice: Promise.resolve({ outcome: 'accepted', platform: 'web' }),
  })
  act(() => {
    window.dispatchEvent(event)
  })
  return { prompt, event }
}

function runStandalone(standalone: boolean) {
  vi.spyOn(window, 'matchMedia').mockImplementation(
    (query: string) =>
      ({
        matches: standalone && query === '(display-mode: standalone)',
        media: query,
        onchange: null,
        addListener: () => {},
        removeListener: () => {},
        addEventListener: () => {},
        removeEventListener: () => {},
        dispatchEvent: () => false,
      }) as unknown as MediaQueryList,
  )
}

beforeAll(() => {
  listenForInstallPrompt()
})

beforeEach(() => {
  vi.mocked(useAccounts).mockReturnValue({
    data: [{ id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' }],
    error: null,
    loading: false,
    refetch: vi.fn(),
  })
  vi.mocked(useSession).mockReturnValue({
    session: { status: 'authenticated', userId: 'user-1', isAdministrator: false, twoFactorEnabled: false },
    activeAccountId: 'acct-1',
    setAuthenticated: vi.fn(),
    setTwoFactorPending: vi.fn(),
    setUnauthenticated: vi.fn(),
    setActiveAccountId: vi.fn(),
    adoptAccounts: vi.fn(),
    setTwoFactorEnabled: vi.fn(),
  })
  runStandalone(false)
})

afterEach(() => {
  vi.restoreAllMocks()
})

// One module holds the browser's offer, so these run in order.
describe('Install app', () => {
  it("isn't shown while the browser hasn't offered it", () => {
    renderNavUser()
    openMenu()
    expect(screen.getByRole('menuitem', { name: 'Settings' })).toBeInTheDocument()
    expect(installItem()).not.toBeInTheDocument()
  })

  it("is shown once offered, keeps the browser's own bar away, and prompts when chosen", async () => {
    const { prompt, event } = offerInstall()
    expect(event.defaultPrevented).toBe(true)
    renderNavUser()
    openMenu()
    fireEvent.click(installItem() as HTMLElement)
    expect(prompt).toHaveBeenCalledTimes(1)
    // One prompt per offer: the item goes.
    openMenu()
    await waitFor(() => expect(installItem()).not.toBeInTheDocument())
  })

  it("isn't shown when running installed", () => {
    runStandalone(true)
    offerInstall()
    renderNavUser()
    openMenu()
    expect(screen.getByRole('menuitem', { name: 'Settings' })).toBeInTheDocument()
    expect(installItem()).not.toBeInTheDocument()
  })

  it('goes once the app is installed', () => {
    offerInstall()
    renderNavUser()
    openMenu()
    expect(installItem()).toBeInTheDocument()
    act(() => {
      window.dispatchEvent(new Event('appinstalled'))
    })
    expect(installItem()).not.toBeInTheDocument()
  })
})
