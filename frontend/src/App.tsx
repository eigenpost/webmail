import { useEffect, useState, type ReactNode } from 'react'
import {
  BrowserRouter,
  Navigate,
  Route,
  Routes,
  useLocation,
  useNavigate,
  useSearchParams,
} from 'react-router'
import { ConnectionBanner } from '@/components/connection-banner'
import { LoginScreen } from '@eigenpost/session/login-screen'
import { NotifyProvider } from '@eigenpost/ui/components/notice-host'
import { Notifier } from '@/components/notifier'
import { AcceptInvitationScreen } from '@/components/accept-invitation-screen'
import { AssistantConsentScreen } from '@/components/assistant-consent-screen'
import { ConfirmRecoveryScreen } from '@/components/confirm-recovery-screen'
import { ForgotPasswordScreen } from '@/components/forgot-password-screen'
import { ResetPasswordScreen } from '@/components/reset-password-screen'
import { SetPasswordScreen } from '@/components/set-password-screen'
import { SecondFactorSetupScreen } from '@/components/second-factor-setup-screen'
import { ProtectedRoute } from '@eigenpost/session/protected-route'
import { SettingsView } from '@/components/settings-view'
import { ShortcutsProvider } from '@/components/shortcuts-dialog'
import { UpdateNotice } from '@/components/update-notice'
import { useTabAccount } from '@/context/account-switch-context'
import { ConnectionProvider } from '@/context/connection-provider'
import { usePreference } from '@/hooks/use-preference'
import { PreferencesProvider } from '@/context/preferences-provider'
import { useT } from '@/i18n'
import { LanguageRoot } from '@/i18n/language-root'
import { SessionProvider } from '@/context/session-context'
import { TrustedSendersProvider } from '@/context/trusted-senders-provider'
import { useAccounts } from '@/hooks/use-accounts'
import { useFolders } from '@/hooks/use-folders'
import { usePushOpen } from '@/hooks/use-push-open'
import { useSession } from '@/hooks/use-session'
import { readLastFolder } from '@/lib/last-folder'
import { readLastMailUrl } from '@/lib/last-mail-url'
import { mailPath, parseMailRoute } from '@/lib/mail-route'
import { safeReturnTo } from '@eigenpost/session/return-to'
import { parseComposePath, parseReadPath } from '@/lib/read-window'
import type { AccountListItem } from '@eigenpost/api/types'

import { Mailbox } from '@/components/mailbox-view'
import { MessageWindow } from '@/components/message-window'
import { CalendarProvider } from '@/components/calendar/calendar-provider'
import { CalendarPage } from '@/components/calendar/calendar-page'
import { ComposeOnlyWindow } from '@/components/compose-only-window'

function Loading() {
  const t = useT()
  return (
    <div className="flex h-app items-center justify-center">
      <p className="text-sm text-muted-foreground">{t('common.loading')}</p>
    </div>
  )
}

function AccountsError({ error }: { error: Error }) {
  const t = useT()
  return (
    <div className="flex h-app items-center justify-center p-4">
      <div role="alert" className="rounded-lg bg-destructive/10 p-4 text-sm text-destructive">
        {t('common.accountsLoadFailed', { message: error.message })}
      </div>
    </div>
  )
}

function NoAccounts() {
  const t = useT()
  // Shouldn't normally happen (login always establishes a primary account), but
  // fail closed with a clear message rather than a blank screen if it does.
  return (
    <div className="flex h-app items-center justify-center p-4">
      <p className="text-sm text-muted-foreground">{t('common.noAccounts')}</p>
    </div>
  )
}

/**
 * `/`: the mail address this tab showed last, else the tab's account's INBOX. With the
 * start folder "last", the folder last opened on this device instead, once the folder
 * list says it still exists.
 */
function MailRedirect() {
  const { session } = useSession()
  const { data: accounts, error } = useAccounts()
  const accountId = useTabAccount(accounts)
  const lastUrl = session.status === 'authenticated' ? readLastMailUrl(session.userId) : null
  const [lastPath, lastSearch = ''] = lastUrl?.split('?') ?? []
  // Only an address that still reads as a mailbox.
  const returnTo = lastUrl !== null && parseMailRoute(lastPath, lastSearch) !== null ? lastUrl : null
  const startFolder = usePreference('startFolder')
  const lastFolder = startFolder === 'last' && accountId !== null ? readLastFolder(accountId) : null
  const remembered = lastFolder !== null && lastFolder.toUpperCase() !== 'INBOX' ? lastFolder : null
  // No request unless a remembered folder needs checking.
  const { data: folders, error: foldersError } = useFolders(
    returnTo === null && remembered !== null && accountId !== null ? accountId : '',
  )

  if (returnTo !== null) return <Navigate to={returnTo} replace />
  // Accounts from the cache still open the mail screen when the request failed (offline).
  if (accounts === null) return error ? <AccountsError error={error} /> : <Loading />
  if (accounts.length === 0) return <NoAccounts />
  if (accountId === null) return <Loading />
  if (remembered !== null && folders === null && foldersError === null) return <Loading />
  const folder = remembered !== null && folders?.some((f) => f.name === remembered) ? remembered : 'INBOX'
  return <Navigate to={mailPath(folder)} replace />
}

/**
 * The person's accounts for a mail screen. A refetch that fails (after a password is fixed,
 * say) clears the list; the screen keeps the last one rather than closing with its open drafts.
 */
function useEntryAccounts() {
  const { data, error } = useAccounts()
  const [lastList, setLastList] = useState<AccountListItem[] | null>(null)
  if (data !== null && data !== lastList) setLastList(data)
  return { accounts: data ?? lastList, error }
}

/**
 * A mailbox address. Only this entry fetches the account list for the mail screen: the mailbox
 * below gets it from here. A uid that isn't a number is replaced by the folder's address first.
 */
function MailEntry() {
  const location = useLocation()
  const navigate = useNavigate()
  const { accounts, error } = useEntryAccounts()
  const accountId = useTabAccount(accounts)
  const route = parseMailRoute(location.pathname, location.search)
  const rewriteTo = route?.rewriteTo
  const state: unknown = location.state

  useEffect(() => {
    if (rewriteTo !== undefined) void navigate(rewriteTo, { replace: true, state })
  }, [rewriteTo, state, navigate])

  if (route === null) return <Navigate to="/" replace />
  if (rewriteTo !== undefined) return <Loading />
  if (accounts === null) return error ? <AccountsError error={error} /> : <Loading />
  if (accounts.length === 0) return <NoAccounts />
  if (accountId === null) return <Loading />
  return <Mailbox accounts={accounts} accountId={accountId} route={route} />
}

/**
 * `/read/<folder>/<uid>`: one message in a window of its own, on the tab's account (a window
 * opened from a tab has a copy of the tab's, see `tab-account.ts`). A uid that isn't one
 * shows the folder.
 */
function ReadEntry() {
  const location = useLocation()
  const { accounts, error } = useEntryAccounts()
  const accountId = useTabAccount(accounts)
  const route = parseReadPath(location.pathname)

  if (route === null) return <Navigate to="/" replace />
  if (route.uid === null) return <Navigate to={mailPath(route.folder)} replace />
  if (accounts === null) return error ? <AccountsError error={error} /> : <Loading />
  if (accounts.length === 0) return <NoAccounts />
  if (accountId === null) return <Loading />
  return <MessageWindow accounts={accounts} accountId={accountId} folder={route.folder} uid={route.uid} />
}

/**
 * `/compose` and `/compose/draft/<uid>`: compose alone in a window of its own, on the tab's account,
 * for a new message or the draft with that UID in the account's Drafts folder. A uid that isn't one
 * shows the inbox.
 */
function ComposeEntry() {
  const location = useLocation()
  const { accounts, error } = useEntryAccounts()
  const accountId = useTabAccount(accounts)
  const route = parseComposePath(location.pathname)

  if (route === null) return <Navigate to="/" replace />
  if (route.draftUid === null) return <Navigate to={mailPath('INBOX')} replace />
  if (accounts === null) return error ? <AccountsError error={error} /> : <Loading />
  if (accounts.length === 0) return <NoAccounts />
  if (accountId === null) return <Loading />
  return <ComposeOnlyWindow accounts={accounts} accountId={accountId} draftUid={route.draftUid} />
}

/** `/calendar`: the calendar filling the mail area, on the tab's account's folder rail. */
function CalendarEntry() {
  const { accounts, error } = useEntryAccounts()
  const accountId = useTabAccount(accounts)
  if (accounts === null) return error ? <AccountsError error={error} /> : <Loading />
  if (accounts.length === 0) return <NoAccounts />
  if (accountId === null) return <Loading />
  return <CalendarPage accountId={accountId} />
}

/** Calendars for the signed-in app; a message's or compose's own window doesn't remind, as the tab
 * it came from already does. */
function Calendars({ children }: { children: ReactNode }) {
  const { pathname } = useLocation()
  const remind = parseReadPath(pathname) === null && parseComposePath(pathname) === null
  return <CalendarProvider remind={remind}>{children}</CalendarProvider>
}

/** New-mail notifications and the tab total, except in a message's or compose's own window: its
 * tab shows the subject, and the tab it came from already notifies. */
function TabNotifier() {
  const { pathname } = useLocation()
  if (parseReadPath(pathname) !== null || parseComposePath(pathname) !== null) return null
  return <Notifier />
}

function SignedInPush({ userId }: { userId: string }) {
  usePushOpen(userId)
  return null
}

/** Push on this device while someone is signed in: its subscription sent again, and a tapped
 * notification's message opened. */
function PushOpen() {
  const { session } = useSession()
  if (session.status !== 'authenticated') return null
  return <SignedInPush key={session.userId} userId={session.userId} />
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

/** Notices, with the Z keycap on Undo while keyboard shortcuts are on. */
function Notices({ children }: { children: ReactNode }) {
  const shortcuts = usePreference('shortcuts')
  return <NotifyProvider shortcuts={shortcuts}>{children}</NotifyProvider>
}

/** The trusted senders of whoever is signed in, started afresh per user. */
function UserTrustedSenders({ children }: { children: ReactNode }) {
  const { session } = useSession()
  const userId = session.status === 'authenticated' ? session.userId : null
  return <TrustedSendersProvider key={userId ?? ''}>{children}</TrustedSendersProvider>
}

function App() {
  return (
    <SessionProvider setupScreen={<SecondFactorSetupScreen />}>
      <ConnectionProvider>
        <PreferencesProvider>
          <LanguageRoot>
            <ConnectionBanner />
            {/* URL changes render at once, not in a transition: the search field is controlled
                by the URL (`q`), and a transition dropped keys typed faster than it settled;
                keys pressed right after a folder click acted on the old folder (R14). */}
            <BrowserRouter useTransitions={false}>
              <Notices>
                <TabNotifier />
                <PushOpen />
                <UpdateNotice />
                <UserTrustedSenders>
                  <ShortcutsProvider>
                    <Calendars>
                    <Routes>
                      <Route path="/login" element={<LoginRoute />} />
                      <Route path="/forgot-password" element={<ForgotPasswordScreen />} />
                      <Route path="/reset-password" element={<ResetPasswordScreen />} />
                      <Route path="/set-password" element={<SetPasswordScreen />} />
                      <Route path="/confirm-recovery" element={<ConfirmRecoveryScreen />} />
                      <Route path="/invite" element={<AcceptInvitationScreen />} />
                      {/* A web assistant's sign-in lands here; signed out, the route signs in first and comes back. */}
                      <Route
                        path="/assistants/consent"
                        element={
                          <ProtectedRoute>
                            <AssistantConsentScreen />
                          </ProtectedRoute>
                        }
                      />
                      <Route
                        path="/settings"
                        element={
                          <ProtectedRoute>
                            <SettingsView />
                          </ProtectedRoute>
                        }
                      />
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
                      <Route
                        path="/settings/accounts/:accountId/:page"
                        element={
                          <ProtectedRoute>
                            <SettingsView />
                          </ProtectedRoute>
                        }
                      />
                      <Route
                        path="/"
                        element={
                          <ProtectedRoute>
                            <MailRedirect />
                          </ProtectedRoute>
                        }
                      />
                      <Route
                        path="/mail/:folder/:uid?"
                        element={
                          <ProtectedRoute>
                            <MailEntry />
                          </ProtectedRoute>
                        }
                      />
                      <Route
                        path="/calendar"
                        element={
                          <ProtectedRoute>
                            <CalendarEntry />
                          </ProtectedRoute>
                        }
                      />
                      <Route
                        path="/read/:folder/:uid"
                        element={
                          <ProtectedRoute>
                            <ReadEntry />
                          </ProtectedRoute>
                        }
                      />
                      <Route
                        path="/compose"
                        element={
                          <ProtectedRoute>
                            <ComposeEntry />
                          </ProtectedRoute>
                        }
                      />
                      <Route
                        path="/compose/draft/:uid"
                        element={
                          <ProtectedRoute>
                            <ComposeEntry />
                          </ProtectedRoute>
                        }
                      />
                      {/* Any other address goes to the mail, through its sign-in check, rather than a blank page. */}
                      <Route path="*" element={<Navigate to="/" replace />} />
                    </Routes>
                    </Calendars>
                  </ShortcutsProvider>
                </UserTrustedSenders>
              </Notices>
            </BrowserRouter>
          </LanguageRoot>
        </PreferencesProvider>
      </ConnectionProvider>
    </SessionProvider>
  )
}

export default App
