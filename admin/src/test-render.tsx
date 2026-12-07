/**
 * Rendering the admin app in tests: the whole app at an address, as a browser opens it, or one page
 * inside the frame it needs. The API is the mock from `test-api.ts`; `signedInAdmin` gives the answers
 * every page behind sign-in asks for.
 */
import type { ReactNode } from 'react'
import { render } from '@testing-library/react'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { vi } from 'vitest'
import { getAdminApp, getSession, getSetup, listAccounts, listDomains } from '@eigenpost/api'
import type { AccessRule, AccessSetting, AdminAppInfo, AdminDomain, ExternalAccountsSetting, ExternalServiceRule, Setting } from '@eigenpost/api/types'
import { NotifyProvider } from '@eigenpost/ui/components/notice-host'
import { TooltipProvider } from '@eigenpost/ui/components/tooltip'
import { SessionProvider } from '@eigenpost/session/session-context'
import { App } from '@/App'
import { AppInfoContext } from '@/app-info-state'
import { DomainsProvider } from '@/domains-provider'

export const ADMIN_ADDRESS = 'alice@example.org'

export function domain(name: string, rest: Partial<AdminDomain> = {}): AdminDomain {
  return { domain: name, ready: true, checkedAt: '2026-11-30T10:00:00Z', mailboxes: 0, disabled: false, catchAll: null, checking: false, signInAt: '', ...rest }
}

/** The `externalAccounts` setting as a fresh install answers it: every service may sign in and be added. */
export function externalAccounts(rest: Partial<ExternalAccountsSetting['services']> = {}): Setting<ExternalAccountsSetting> {
  const rule = (): ExternalServiceRule => ({ signIn: true, addAccount: true })
  return {
    value: {
      services: {
        google: rule(),
        microsoft: rule(),
        yahoo: rule(),
        icloud: rule(),
        fastmail: rule(),
        zoho: rule(),
        aol: rule(),
        gmx: rule(),
        ...rest,
      },
    },
    source: 'default',
    fileSet: false,
  }
}

/**
 * The `access` setting as a fresh install with a bundled server answers it: every built-in rule signing in and
 * adding, with `patterns` between the services and everything else.
 */
export function access(patterns: AccessRule[] = []): Setting<AccessSetting> {
  const both = (match: string): AccessRule => ({ match, signIn: true, addAccount: true })
  const services = ['google', 'microsoft', 'yahoo', 'icloud', 'fastmail', 'zoho', 'aol', 'gmx'].map((service) => both(`service:${service}`))
  return { value: { rules: [both('own'), ...services, ...patterns, both('*')], domains: [], blocklist: [] }, source: 'default', fileSet: false }
}

/** The answers behind sign-in: setup done, an administrator signed in, the app's information, domains. */
export function signedInAdmin({ app = {}, domains = [domain('example.org')] }: { app?: Partial<AdminAppInfo>; domains?: AdminDomain[] } = {}) {
  vi.mocked(getSetup).mockResolvedValue({ needed: false, step: 'done', bundled: true })
  vi.mocked(getSession).mockResolvedValue({
    userId: 'u1',
    isAdministrator: true,
    twoFactorEnabled: true,
    accessToken: 'token',
    accessTokenExpiresAt: '2099-01-01T00:00:00Z',
  })
  vi.mocked(listAccounts).mockResolvedValue([{ id: 'a1', imapUsername: ADMIN_ADDRESS, address: ADMIN_ADDRESS, isPrimary: true, credentialStatus: 'ok' }])
  vi.mocked(getAdminApp).mockResolvedValue({ webmailUrl: 'https://mail.example.org', version: 'v0.0.15', bundled: true, ...app })
  vi.mocked(listDomains).mockResolvedValue(domains)
}

/** The whole admin app at `path`, as a browser opens it. */
export function renderApp(path: string) {
  window.history.replaceState(null, '', path)
  return render(<App />)
}

/** Where the app is now: path and query. */
export function currentUrl(): URL {
  return new URL(window.location.href)
}

let router: ReturnType<typeof createMemoryRouter> | null = null

/** The address a page rendered by `renderPage` is at now. */
export function pageLocation(): URL {
  if (router === null) throw new Error('pageLocation needs renderPage first')
  const { pathname, search } = router.state.location
  return new URL(`${pathname}${search}`, 'http://localhost')
}

/**
 * One page at `path`, in the frame it needs (router, notices, tooltips, the app's information and the
 * shared domain list); `bundled` is whether Eigenpost runs the mail server, `route` the page's route pattern
 * (`/domains/:domain/mailboxes`) where it reads from the address.
 */
export function renderPage(
  page: ReactNode,
  path: string,
  { bundled = true, app = {}, route = '*' }: { bundled?: boolean; app?: Partial<AdminAppInfo>; route?: string } = {},
) {
  const info: AdminAppInfo = { webmailUrl: null, version: null, bundled, ...app }
  router = createMemoryRouter([{ path: route, element: page }], { initialEntries: [path] })
  return render(
    <TooltipProvider>
      <SessionProvider>
        <NotifyProvider>
          <AppInfoContext.Provider value={info}>
            <DomainsProvider>
              <RouterProvider router={router} />
            </DomainsProvider>
          </AppInfoContext.Provider>
        </NotifyProvider>
      </SessionProvider>
    </TooltipProvider>,
  )
}

/** Opens the page at `url` (another host than jsdom's own), as when the admin app is open on that address. */
export function openOn(url: string): void {
  const environment = (globalThis as unknown as { jsdom?: { reconfigure(options: { url: string }): void } }).jsdom
  if (environment === undefined) throw new Error('openOn needs the jsdom environment')
  environment.reconfigure({ url })
}
