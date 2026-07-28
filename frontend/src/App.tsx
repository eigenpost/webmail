import { useEffect, useState } from 'react'
import { BrowserRouter, Route, Routes } from 'react-router'
import { AdminRecoveryView } from '@/components/admin-recovery-view'
import { AppSidebar } from '@/components/app-sidebar'
import { LoginForm } from '@/components/login-form'
import { MessageList } from '@/components/message-list'
import { MessageView } from '@/components/message-view'
import { AdminRoute, ProtectedRoute } from '@/components/protected-route'
import { TwoFactorChallenge } from '@/components/two-factor-challenge'
import { SidebarInset, SidebarProvider } from '@/components/ui/sidebar'
import { SessionProvider } from '@/context/session-context'
import { useAccounts } from '@/hooks/use-accounts'
import { useSession } from '@/hooks/use-session'

/**
 * Once a person is authenticated, `session-context.tsx`'s `activeAccountId` starts out
 * `null` until `use-accounts.ts`'s first fetch resolves and a primary account can be
 * selected (data-model.md's "initialized to the primary account's id on login" note).
 * `MailboxView` owns that one-time initialization itself (rather than relying on
 * `AccountSwitcher` to do it as a side effect of being rendered) so every child that
 * needs a real `accountId` — `FolderList`, `MessageList`, `MessageView`,
 * `FiltersButton`, `ComposeButton` — can assume a non-null id and never falls back to
 * a fake one (T058 removed the prior hardcoded-fallback-account-id bridge).
 */
function MailboxView() {
  const { activeAccountId, setActiveAccountId } = useSession()
  const { data: accounts, loading, error } = useAccounts()

  useEffect(() => {
    if (activeAccountId !== null || !accounts) return
    const primary = accounts.find((account) => account.isPrimary)
    if (primary) {
      setActiveAccountId(primary.id)
    }
  }, [accounts, activeAccountId, setActiveAccountId])

  const [selectedFolder, setSelectedFolder] = useState<string | null>(null)
  const [selectedUid, setSelectedUid] = useState<number | null>(null)

  function handleSelectFolder(folderName: string) {
    setSelectedFolder(folderName)
    setSelectedUid(null)
  }

  if (activeAccountId === null) {
    if (error) {
      return (
        <div className="flex h-svh items-center justify-center p-4">
          <div role="alert" className="rounded-lg bg-destructive/10 p-4 text-sm text-destructive">
            Couldn't load your accounts: {error.message}
          </div>
        </div>
      )
    }
    if (!loading && accounts && accounts.length === 0) {
      // Shouldn't normally happen (login always establishes a primary account), but
      // fail closed with a clear message rather than a blank screen if it does.
      return (
        <div className="flex h-svh items-center justify-center p-4">
          <p className="text-sm text-muted-foreground">No mail accounts are configured yet.</p>
        </div>
      )
    }
    return (
      <div className="flex h-svh items-center justify-center">
        <p className="text-sm text-muted-foreground">Loading your accounts…</p>
      </div>
    )
  }

  const accountId = activeAccountId
  const imapUsername = accounts?.find((account) => account.id === accountId)?.imapUsername ?? accountId

  return (
    <SidebarProvider className="h-svh">
      <AppSidebar
        accountId={accountId}
        imapUsername={imapUsername}
        selectedFolder={selectedFolder}
        onSelectFolder={handleSelectFolder}
      />
      <SidebarInset>
        <div className="grid min-h-0 flex-1 grid-cols-[20rem_1fr]">
          <section className="min-h-0 overflow-y-auto border-r">
            <MessageList
              accountId={accountId}
              folder={selectedFolder}
              selectedUid={selectedUid}
              onSelectMessage={setSelectedUid}
            />
          </section>
          <main className="flex min-h-0 flex-col">
            <MessageView accountId={accountId} folder={selectedFolder} uid={selectedUid} />
          </main>
        </div>
      </SidebarInset>
    </SidebarProvider>
  )
}

/**
 * `/login` route: renders `TwoFactorChallenge` while `session-context.tsx`'s state is
 * `two-factor-pending` (FR-006's second step), `LoginForm` otherwise — including
 * while `authenticated` (a person navigating back to `/login` mid-session sees the
 * form rather than a blank screen; `ProtectedRoute` is what actually keeps them out
 * of protected content, not this screen) (FR-002, FR-003).
 */
function LoginScreen() {
  const { session } = useSession()

  if (session.status === 'two-factor-pending') {
    return <TwoFactorChallenge pendingLoginToken={session.pendingLoginToken} />
  }

  return <LoginForm />
}

function App() {
  return (
    <SessionProvider>
      <BrowserRouter>
        <Routes>
          <Route path="/login" element={<LoginScreen />} />
          <Route
            path="/admin"
            element={
              <AdminRoute>
                <AdminRecoveryView />
              </AdminRoute>
            }
          />
          <Route
            path="/"
            element={
              <ProtectedRoute>
                <MailboxView />
              </ProtectedRoute>
            }
          />
        </Routes>
      </BrowserRouter>
    </SessionProvider>
  )
}

export default App
