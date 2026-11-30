/**
 * The admin app: its own sign-in (administrators only, two-factor and Google/Microsoft included), then
 * the shell with one page per section. The session is this host's own: signing in here never signs
 * in to the webmail, or the other way round.
 */
import { useEffect, useSyncExternalStore, type ReactNode } from 'react'
import { BrowserRouter, Navigate, Route, Routes, useSearchParams } from 'react-router'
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
import { SECTIONS } from '@/section-list'

/** `<html lang dir>` and the components' reading direction follow the language showing. */
function LanguageRoot({ children }: { children: ReactNode }) {
  const active = useSyncExternalStore(subscribeLanguage, getLanguage)
  useEffect(() => applyDocumentLanguage(active), [active])
  return <DirectionProvider direction={directionOf(active)}>{children}</DirectionProvider>
}

/** Light or dark as the system is, live; `/theme-init.js` set it before the first paint. */
function useSystemTheme() {
  useEffect(() => {
    const query = window.matchMedia('(prefers-color-scheme: dark)')
    const apply = () => document.documentElement.classList.toggle('dark', query.matches)
    query.addEventListener('change', apply)
    return () => query.removeEventListener('change', apply)
  }, [])
}

/** `/login`: the sign-in screen, or once signed in the page it came from. */
function LoginRoute() {
  const { session } = useSession()
  const [searchParams] = useSearchParams()
  if (session.status === 'authenticated') {
    return <Navigate to={safeReturnTo(searchParams.get('returnTo'))} replace />
  }
  // The admin app has no password reset of its own: that is the webmail's.
  return <LoginScreen forgotPassword={false} />
}

/** Signed in, and an administrator: the shell. Anyone else is told so. */
function AdminGate() {
  const { session } = useSession()
  if (session.status === 'authenticated' && !session.isAdministrator) return <NotAdministrator />
  return <AdminShell />
}

export function App() {
  useSystemTheme()
  return (
    <TooltipProvider>
      <SessionProvider>
        <LanguageRoot>
          <BrowserRouter>
            <NotifyProvider>
              <Routes>
                <Route path="/login" element={<LoginRoute />} />
                <Route
                  element={
                    <ProtectedRoute>
                      <AdminGate />
                    </ProtectedRoute>
                  }
                >
                  <Route index element={<Navigate to={`/${SECTIONS[0].path}`} replace />} />
                  {SECTIONS.map((section) => (
                    <Route key={section.path} path={section.path} element={<section.Component />} />
                  ))}
                  <Route path="*" element={<Navigate to={`/${SECTIONS[0].path}`} replace />} />
                </Route>
              </Routes>
            </NotifyProvider>
          </BrowserRouter>
        </LanguageRoot>
      </SessionProvider>
    </TooltipProvider>
  )
}
