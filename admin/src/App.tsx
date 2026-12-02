/**
 * The admin app: setup while the install has no administrator yet, then its own sign-in (administrators only, two-factor and Google/Microsoft included), then
 * the shell with one page per section. The session is this host's own: signing in here never signs
 * in to the webmail, or the other way round.
 */
import { useEffect, useSyncExternalStore, type ReactNode } from 'react'
import { BrowserRouter, Navigate, Route, Routes, useLocation, useSearchParams } from 'react-router'
import { DirectionProvider } from '@base-ui/react/direction-provider'
import { applyDocumentLanguage, directionOf } from '@imapio/i18n/document-language'
import { LoginScreen } from '@imapio/session/login-screen'
import { ProtectedRoute } from '@imapio/session/protected-route'
import { safeReturnTo } from '@imapio/session/return-to'
import { SessionProvider } from '@imapio/session/session-context'
import { useSession } from '@imapio/session/use-session'
import { NotifyProvider } from '@imapio/ui/components/notice-host'
import { TooltipProvider } from '@imapio/ui/components/tooltip'
import { getLanguage, subscribeLanguage } from '@/i18n'
import { AdminShell, NotAdministrator } from '@/shell'
import { DOMAIN_PAGES, SECTIONS } from '@/section-list'
import { BrandEditor } from '@/sections/brands-section'
import { DomainLayout } from '@/sections/domains-section'
import { DOMAIN_HOME, domainPath } from '@/domains-state'
import { applyTheme, useTheme } from '@/device-prefs'
import { BundledOnly } from '@/bundled-only'
import { SetupGate } from '@/setup/setup-gate'

/** `<html lang dir>` and the components' reading direction follow the language showing. */
function LanguageRoot({ children }: { children: ReactNode }) {
  const active = useSyncExternalStore(subscribeLanguage, getLanguage)
  useEffect(() => applyDocumentLanguage(active), [active])
  return <DirectionProvider direction={directionOf(active)}>{children}</DirectionProvider>
}

/**
 * Light or dark as chosen on this device, or as the system is, live; `/theme-init.js` set it before
 * the first paint.
 */
function useDeviceTheme() {
  const theme = useTheme()
  useEffect(() => {
    applyTheme()
    if (theme !== 'system') return
    const query = window.matchMedia('(prefers-color-scheme: dark)')
    query.addEventListener('change', applyTheme)
    return () => query.removeEventListener('change', applyTheme)
  }, [theme])
}

/** `/login`: the sign-in screen, or once signed in the page it came from. */
function LoginRoute() {
  const { session } = useSession()
  const [searchParams] = useSearchParams()
  if (session.status === 'authenticated') {
    return <Navigate to={safeReturnTo(searchParams.get('returnTo'))} replace />
  }
  // The admin app has no password reset of its own: that is the webmail's.
  return <LoginScreen forgotPassword={false} providers={false} />
}

/**
 * Addresses from before a domain's pages lived under it, and from before Settings had a page per
 * group: `/mailboxes?domain=example.org` goes to that domain's Mailboxes, the rest to where the page is now.
 */
function Moved({ page }: { page: 'mailboxes' | 'addresses' | 'import' | 'domains' | 'settings' }) {
  const { search, hash } = useLocation()
  const params = new URLSearchParams(search)
  if (page === 'settings') {
    const group = hash.slice(1)
    return <Navigate to={group === 'mail' || group === 'admin-app' || group === 'assistants' ? `/settings/${group}` : '/accounts'} replace />
  }
  const domain = params.get('domain')?.toLowerCase()
  if (!domain) return <Navigate to="/domains" replace />
  params.delete('domain')
  const rest = params.toString()
  const target = domainPath(domain, page === 'domains' ? 'checks' : page)
  return <Navigate to={rest ? `${target}?${rest}` : target} replace />
}

/** Signed in, and an administrator: the shell. Anyone else is told so. */
function AdminGate() {
  const { session } = useSession()
  if (session.status === 'authenticated' && !session.isAdministrator) return <NotAdministrator />
  return <AdminShell />
}

export function App() {
  useDeviceTheme()
  return (
    <TooltipProvider>
      <SessionProvider>
        <LanguageRoot>
          <BrowserRouter>
            <NotifyProvider>
              <SetupGate>
                <Routes>
                  <Route path="/login" element={<LoginRoute />} />
                  <Route
                    element={
                      <ProtectedRoute>
                        <AdminGate />
                      </ProtectedRoute>
                    }
                  >
                    {SECTIONS.map((section) =>
                      section.path === '' ? (
                        <Route key="" index element={<section.Component />} />
                      ) : (
                        <Route
                          key={section.path}
                          path={section.path}
                          element={section.bundledOnly ? <BundledOnly section={section} /> : <section.Component />}
                        />
                      ),
                    )}
                    <Route path="domains/:domain" element={<DomainLayout pages={DOMAIN_PAGES} />}>
                      <Route index element={<Navigate to={DOMAIN_HOME} replace />} />
                      {DOMAIN_PAGES.map((page) => (
                        <Route key={page.path} path={page.path} element={<page.Component />} />
                      ))}
                    </Route>
                    <Route path="brands/:id" element={<BrandEditor />} />
                    {(['mailboxes', 'addresses', 'import', 'settings'] as const).map((page) => (
                      <Route key={page} path={page} element={<Moved page={page} />} />
                    ))}
                    <Route path="brand" element={<Navigate to="/brands" replace />} />
                    <Route path="administrators" element={<Navigate to="/users" replace />} />
                    <Route path="invitations" element={<Navigate to="/domains" replace />} />
                    <Route path="recovery" element={<Navigate to="/activity" replace />} />
                    <Route path="*" element={<Navigate to="/" replace />} />
                  </Route>
                </Routes>
              </SetupGate>
            </NotifyProvider>
          </BrowserRouter>
        </LanguageRoot>
      </SessionProvider>
    </TooltipProvider>
  )
}
