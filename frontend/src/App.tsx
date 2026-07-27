import { useEffect, useState } from 'react'
import { BrowserRouter, Link, Route, Routes } from 'react-router'
import { AccountSwitcher } from '@/components/account-switcher'
import { AdminRecoveryView } from '@/components/admin-recovery-view'
import { Button, buttonVariants } from '@/components/ui/button'
import { ComposeButton } from '@/components/compose-button'
import { FiltersButton } from '@/components/filters-button'
import { FolderList } from '@/components/folder-list'
import { LoginForm } from '@/components/login-form'
import { MessageList } from '@/components/message-list'
import { MessageView } from '@/components/message-view'
import { AdminRoute, ProtectedRoute } from '@/components/protected-route'
import { TwoFactorChallenge } from '@/components/two-factor-challenge'
import { TwoFactorSettings } from '@/components/two-factor-settings'
import { SessionProvider } from '@/context/session-context'
import { useAccounts } from '@/hooks/use-accounts'
import { useSession } from '@/hooks/use-session'
import { logout } from '@/lib/api'

/**
 * Explicit sign-out action (FR-007, FR-008): calls `logout`, then clears
 * `session-context.tsx`'s state via `setUnauthenticated` regardless of the network
 * outcome — `logout` is documented idempotent/204 on the backend side, and even if
 * the request itself fails (e.g. offline), clearing local session state is still the
 * correct fail-safe so `ProtectedRoute` redirects to `/login` and no stale mail data
 * remains reachable (FR-008's "MUST clear any previously displayed mail data from
 * view").
 */
function SignOutButton() {
  const { setUnauthenticated } = useSession()
  const [signingOut, setSigningOut] = useState(false)

  async function handleSignOut() {
    setSigningOut(true)
    try {
      await logout()
    } catch {
      // Fail-safe: clear local session state regardless (see doc comment above).
    } finally {
      setUnauthenticated()
      setSigningOut(false)
    }
  }

  return (
    <Button type="button" variant="outline" onClick={handleSignOut} disabled={signingOut}>
      {signingOut ? 'Signing out…' : 'Sign out'}
    </Button>
  )
}

/**
 * Nav entry to `/admin`, shown only when `session-context.tsx`'s `isAdministrator` is
 * true (FR-019) — hiding it for anyone else is purely a UX nicety, since `AdminRoute`
 * already enforces the real "genuinely inaccessible" guarantee on the route itself;
 * showing this link to everyone would still be safe, but hiding it avoids a
 * misleadingly reachable-looking link for people who can't use it.
 */
function AdminNavLink() {
  const { session } = useSession()
  if (session.status !== 'authenticated' || !session.isAdministrator) {
    return null
  }
  return (
    <Link to="/admin" className={buttonVariants({ variant: 'outline' })}>
      Admin recovery
    </Link>
  )
}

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

  return (
    <div className="flex h-svh flex-col">
      <header className="flex items-center justify-between border-b px-4 py-3">
        <h1 className="text-lg font-semibold">Imapio</h1>
        <div className="flex items-center gap-2">
          <AccountSwitcher />
          <FiltersButton accountId={accountId} />
          <TwoFactorSettings />
          <AdminNavLink />
          <ComposeButton accountId={accountId} />
          <SignOutButton />
        </div>
      </header>
      <div className="grid min-h-0 flex-1 grid-cols-[16rem_20rem_1fr]">
        <aside className="min-h-0 overflow-y-auto border-r">
          <FolderList
            accountId={accountId}
            selectedFolder={selectedFolder}
            onSelectFolder={handleSelectFolder}
          />
        </aside>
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
    </div>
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
