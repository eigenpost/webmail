import { type ReactNode } from 'react'
import {
  BrowserRouter,
  Navigate,
  Route,
  Routes,
  useParams,
  useSearchParams,
} from 'react-router'
import { ConnectionBanner } from '@/components/connection-banner'
import { LoginScreen } from '@/components/login-screen'
import { NotifyProvider } from '@/components/notice-host'
import { Notifier } from '@/components/notifier'
import { AcceptInvitationScreen } from '@/components/accept-invitation-screen'
import { ConfirmRecoveryScreen } from '@/components/confirm-recovery-screen'
import { ForgotPasswordScreen } from '@/components/forgot-password-screen'
import { ResetPasswordScreen } from '@/components/reset-password-screen'
import { ProtectedRoute } from '@/components/protected-route'
import { SettingsView } from '@/components/settings-view'
import { ShortcutsProvider } from '@/components/shortcuts-dialog'
import { ConnectionProvider } from '@/context/connection-provider'
import { usePreference } from '@/hooks/use-preference'
import { PreferencesProvider } from '@/context/preferences-provider'
import { useT } from '@/i18n'
import { LanguageRoot } from '@/i18n/language-root'
import { SessionProvider } from '@/context/session-context'
import { TrustedSendersProvider } from '@/context/trusted-senders-provider'
import { useAccounts } from '@/hooks/use-accounts'
import { useFolders } from '@/hooks/use-folders'
import { useSession } from '@/hooks/use-session'
import { readLastFolder } from '@/lib/last-folder'
import { readLastMailUrl } from '@/lib/last-mail-url'
import { mailPath, parseMailRoute, safeReturnTo } from '@/lib/mail-route'

import { Mailbox } from '@/components/mailbox-view'

/**
 * `/` and `/mail/:accountId`: the active account's INBOX, else the primary account's
 * (spec 020 R9). Waits for the account list, which says which accounts exist. With the
 * start folder "last", the folder last opened on this device instead, once the
 * folder list says it still exists.
 */
function MailRedirect() {
  const t = useT()
  const { activeAccountId, session } = useSession()
  const { accountId: routeAccountId } = useParams()
  const { data: accounts, loading, error } = useAccounts()
  // `/` (Back to Mail) returns to the mail URL last shown in this tab, if its account
  // is still there.
  const lastUrl =
    routeAccountId === undefined && session.status === 'authenticated' ? readLastMailUrl(session.userId) : null
  const lastAccountId = lastUrl === null ? null : (parseMailRoute(lastUrl.split('?')[0], '')?.accountId ?? null)
  const returnTo = lastUrl !== null && accounts?.some((account) => account.id === lastAccountId) ? lastUrl : null
  const startFolder = usePreference('startFolder')
  const target =
    accounts?.find((account) => account.id === (routeAccountId ?? activeAccountId)) ??
    accounts?.find((account) => account.isPrimary) ??
    accounts?.[0]
  const lastFolder = startFolder === 'last' && target ? readLastFolder(target.id) : null
  const remembered = lastFolder !== null && lastFolder.toUpperCase() !== 'INBOX' ? lastFolder : null
  // No request unless a remembered folder needs checking.
  const { data: folders, error: foldersError } = useFolders(
    returnTo === null && remembered !== null && target ? target.id : '',
  )

  if (returnTo !== null) return <Navigate to={returnTo} replace />

  if (target && remembered !== null && folders === null && foldersError === null) {
    return (
      <div className="flex h-app items-center justify-center">
        <p className="text-sm text-muted-foreground">{t('common.loading')}</p>
      </div>
    )
  }
  if (target) {
    const folder = remembered !== null && folders?.some((f) => f.name === remembered) ? remembered : 'INBOX'
    return <Navigate to={mailPath(target.id, folder)} replace />
  }
  if (error) {
    return (
      <div className="flex h-app items-center justify-center p-4">
        <div role="alert" className="rounded-lg bg-destructive/10 p-4 text-sm text-destructive">
          {t('common.accountsLoadFailed', { message: error.message })}
        </div>
      </div>
    )
  }
  if (!loading && accounts && accounts.length === 0) {
    // Shouldn't normally happen (login always establishes a primary account), but
    // fail closed with a clear message rather than a blank screen if it does.
    return (
      <div className="flex h-app items-center justify-center p-4">
        <p className="text-sm text-muted-foreground">{t('common.noAccounts')}</p>
      </div>
    )
  }
  return (
    <div className="flex h-app items-center justify-center">
      <p className="text-sm text-muted-foreground">{t('common.loading')}</p>
    </div>
  )
}

/** `/login`: the sign-in screen, or while signed in the mail screen (`returnTo` when it
 * is a path here). */
function LoginRoute() {
  const { session } = useSession()
  const [searchParams] = useSearchParams()
  if (session.status === 'authenticated') {
    return <Navigate to={safeReturnTo(searchParams.get('returnTo'))} replace />
  }
  return <LoginScreen />
}

/** `/accounts/:accountId` (before spec 020): the account's row in Settings. */
function AccountRedirect() {
  const { accountId = '' } = useParams()
  return <Navigate to={`/settings/accounts/${encodeURIComponent(accountId)}`} replace />
}

/** The trusted senders of whoever is signed in, started afresh per user. */
function UserTrustedSenders({ children }: { children: ReactNode }) {
  const { session } = useSession()
  const userId = session.status === 'authenticated' ? session.userId : null
  return <TrustedSendersProvider key={userId ?? ''}>{children}</TrustedSendersProvider>
}

function App() {
  return (
    <SessionProvider>
      <ConnectionProvider>
        <PreferencesProvider>
          <LanguageRoot>
            <ConnectionBanner />
            {/* URL changes render at once, not in a transition: the search field is controlled
                by the URL (`q`), and a transition dropped keys typed faster than it settled;
                keys pressed right after a folder click acted on the old folder (R14). */}
            <BrowserRouter useTransitions={false}>
              <NotifyProvider>
                <Notifier />
                <UserTrustedSenders>
                  <ShortcutsProvider>
                    <Routes>
                      <Route path="/login" element={<LoginRoute />} />
                      <Route path="/forgot-password" element={<ForgotPasswordScreen />} />
                      <Route path="/reset-password" element={<ResetPasswordScreen />} />
                      <Route path="/confirm-recovery" element={<ConfirmRecoveryScreen />} />
                      <Route path="/invite" element={<AcceptInvitationScreen />} />
                      <Route path="/mail" element={<Navigate to="/" replace />} />
                      <Route path="/settings" element={<Navigate to="/settings/appearance" replace />} />
                      <Route
                        path="/settings/:section"
                        element={
                          <ProtectedRoute>
                            <SettingsView />
                          </ProtectedRoute>
                        }
                      />
                      <Route
                        path="/settings/accounts/:accountId"
                        element={
                          <ProtectedRoute>
                            <SettingsView />
                          </ProtectedRoute>
                        }
                      />
                      <Route path="/accounts/:accountId" element={<AccountRedirect />} />
                      <Route
                        path="/"
                        element={
                          <ProtectedRoute>
                            <MailRedirect />
                          </ProtectedRoute>
                        }
                      />
                      <Route
                        path="/mail/:accountId"
                        element={
                          <ProtectedRoute>
                            <MailRedirect />
                          </ProtectedRoute>
                        }
                      />
                      <Route
                        path="/mail/:accountId/:folder/:uid?"
                        element={
                          <ProtectedRoute>
                            <Mailbox />
                          </ProtectedRoute>
                        }
                      />
                    </Routes>
                  </ShortcutsProvider>
                </UserTrustedSenders>
              </NotifyProvider>
            </BrowserRouter>
          </LanguageRoot>
        </PreferencesProvider>
      </ConnectionProvider>
    </SessionProvider>
  )
}

export default App
