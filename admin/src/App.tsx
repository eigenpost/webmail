/**
 * The admin app: setup while the install has no administrator yet, then its own sign-in (administrators only, two-factor and Google/Microsoft included), then
 * the shell with one page per section. The session is this host's own: signing in here never signs
 * in to the webmail, or the other way round.
 */
import { useEffect, useSyncExternalStore, type ReactNode } from 'react'
import { BrowserRouter, Navigate, Route, Routes, useSearchParams } from 'react-router'
import { DirectionProvider } from '@base-ui/react/direction-provider'
import { applyDocumentLanguage, directionOf } from '@eigenpost/i18n/document-language'
import { LoginScreen } from '@eigenpost/session/login-screen'
import { ProtectedRoute } from '@eigenpost/session/protected-route'
import { safeReturnTo } from '@eigenpost/session/return-to'
import { SessionProvider } from '@eigenpost/session/session-context'
import { useSession } from '@eigenpost/session/use-session'
import { NotifyProvider } from '@eigenpost/ui/components/notice-host'
import { TooltipProvider } from '@eigenpost/ui/components/tooltip'
import { getLanguage, subscribeLanguage } from '@/i18n'
import { AdminShell, NotAdministrator } from '@/shell'
import { DOMAIN_PAGES, SECTIONS } from '@/section-list'
import { BrandEditor } from '@/sections/brands-section'
import { DomainLayout } from '@/sections/domains-section'
import { MailboxPage } from '@/sections/mailbox-page'
import { DOMAIN_HOME } from '@/domains-state'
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
                    <Route path="domains/:domain/mailboxes/:address/:tab?" element={<MailboxPage />} />
                    <Route path="domains/:domain" element={<DomainLayout pages={DOMAIN_PAGES} />}>
                      <Route index element={<Navigate to={DOMAIN_HOME} replace />} />
                      {DOMAIN_PAGES.map((page) => (
                        <Route key={page.path} path={page.path} element={<page.Component />} />
                      ))}
                    </Route>
                    <Route path="brands/:id" element={<BrandEditor />} />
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
