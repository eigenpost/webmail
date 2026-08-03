/**
 * `AccountDetailView` is the per-account page, routed at `/accounts/:accountId`
 * behind `protected-route.tsx`'s `ProtectedRoute`. It's where `nav-user.tsx`'s
 * current-account card now links (it used to be dead space — clicking it did
 * nothing) and is the one place that actually manages a single account: switching to
 * it, updating its stored credentials, and removing it. `account-settings-section.tsx`
 * (Settings → Accounts) stays a clean switch/add overview and links here via each
 * row's "Manage" action rather than carrying its own Update/Remove buttons.
 *
 * Removal follows the same rules as the section it moved out of: disabled for the
 * primary account (FR-012, enforced client-side in addition to the backend's own
 * `primary_account_immutable` rejection), and if the account being viewed here is the
 * active one, the active account resets to the primary account's id (FR-013) before
 * navigating back to the accounts list — staying on this page would otherwise show a
 * detail page for an account that no longer exists.
 */
import { useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { ArrowLeftIcon } from 'lucide-react'
import { CredentialUpdateDialog } from '@/components/credential-update-dialog'
import { Avatar, AvatarFallback } from '@/components/ui/avatar'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { useAccounts } from '@/hooks/use-accounts'
import { useSession } from '@/hooks/use-session'
import { ApiError, removeAccount } from '@/lib/api'

/** Cosmetic-only display label derived from an email's local-part — see
 * `nav-user.tsx`'s module doc comment for why: Imapio's `User` has no name field. */
function nameFromEmail(email: string): string {
  const localPart = email.split('@')[0] ?? email
  const words = localPart.split(/[._-]+/).filter(Boolean)
  if (words.length === 0) return email
  return words.map((word) => word[0]!.toUpperCase() + word.slice(1)).join(' ')
}

function initialsFor(displayName: string): string {
  const words = displayName.trim().split(/\s+/).filter(Boolean)
  if (words.length >= 2) return (words[0]![0]! + words[1]![0]!).toUpperCase()
  return displayName.slice(0, 2).toUpperCase()
}

export function AccountDetailView() {
  const { accountId } = useParams<{ accountId: string }>()
  const navigate = useNavigate()
  const { data: accounts, loading, error, refetch } = useAccounts()
  const { activeAccountId, setActiveAccountId } = useSession()

  const [removing, setRemoving] = useState(false)
  const [removeError, setRemoveError] = useState<string | null>(null)
  const [updateOpen, setUpdateOpen] = useState(false)

  const account = accounts?.find((a) => a.id === accountId) ?? null
  const isActive = activeAccountId === accountId

  async function handleRemove() {
    if (!account) return
    setRemoveError(null)
    setRemoving(true)
    try {
      await removeAccount(account.id)
      if (isActive) {
        // FR-013: automatically switch the view to the primary account.
        const primary = accounts?.find((a) => a.isPrimary && a.id !== account.id)
        setActiveAccountId(primary?.id ?? null)
      }
      navigate('/settings')
    } catch (err) {
      setRemoveError(err instanceof ApiError ? err.message : 'Could not remove this account. Please try again.')
      setRemoving(false)
    }
  }

  return (
    <div className="flex h-svh flex-col">
      <header className="flex items-center gap-3 border-b p-4">
        <Button type="button" variant="ghost" size="sm" render={<Link to="/settings" />}>
          <ArrowLeftIcon />
          Back to Settings
        </Button>
        <h1 className="text-sm font-semibold">Account</h1>
      </header>

      <main className="min-h-0 flex-1 overflow-y-auto p-6">
        {loading && (
          <div className="flex max-w-lg flex-col gap-6" role="status">
            <span className="sr-only">Loading account…</span>
            <div className="flex items-center gap-3 rounded-lg border p-4">
              <Skeleton className="size-10 shrink-0 rounded-full" />
              <div className="flex min-w-0 flex-1 flex-col gap-1.5">
                <Skeleton className="h-4 w-1/3" />
                <Skeleton className="h-3 w-1/2" />
              </div>
            </div>
            <div className="flex flex-col gap-2">
              <Skeleton className="h-9 w-40" />
              <Skeleton className="h-9 w-40" />
            </div>
          </div>
        )}

        {error && (
          <div role="alert" className="max-w-lg rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
            {error.message}
          </div>
        )}

        {!loading && !error && !account && (
          <div className="flex max-w-lg flex-col gap-3">
            <p className="text-sm text-muted-foreground">
              This account no longer exists, or you don't have access to it.
            </p>
            <Button type="button" variant="outline" render={<Link to="/settings" />} className="self-start">
              Back to Settings
            </Button>
          </div>
        )}

        {account && (
          <div className="flex max-w-lg flex-col gap-6">
            <div className="flex items-center gap-3 rounded-lg border p-4">
              <Avatar size="lg">
                <AvatarFallback>{initialsFor(nameFromEmail(account.imapUsername))}</AvatarFallback>
              </Avatar>
              <div className="grid min-w-0 flex-1 gap-0.5">
                <span className="truncate text-sm font-semibold">{nameFromEmail(account.imapUsername)}</span>
                <span className="truncate text-xs text-muted-foreground">{account.imapUsername}</span>
              </div>
              <div className="flex shrink-0 flex-wrap justify-end gap-1">
                {account.isPrimary && (
                  <span className="rounded bg-primary/10 px-1.5 py-0.5 text-xs text-primary">primary</span>
                )}
                {isActive && <span className="rounded bg-muted-foreground/10 px-1.5 py-0.5 text-xs">active</span>}
                {account.credentialStatus === 'needs_update' && (
                  <span className="rounded bg-amber-500/10 px-1.5 py-0.5 text-xs whitespace-nowrap text-amber-700 dark:text-amber-400">
                    needs update
                  </span>
                )}
              </div>
            </div>

            {removeError && (
              <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
                {removeError}
              </div>
            )}

            <div className="flex flex-col gap-2">
              {!isActive && (
                <Button type="button" variant="outline" onClick={() => setActiveAccountId(account.id)} className="self-start">
                  Switch to this account
                </Button>
              )}
              <Button type="button" variant="outline" onClick={() => setUpdateOpen(true)} className="self-start">
                Update credentials
              </Button>
              <Button
                type="button"
                variant="destructive"
                disabled={account.isPrimary || removing}
                onClick={handleRemove}
                className="self-start"
              >
                {removing ? 'Removing…' : 'Remove account'}
              </Button>
              {account.isPrimary && (
                <p className="text-xs text-muted-foreground">Your primary account can't be removed.</p>
              )}
            </div>

            <CredentialUpdateDialog
              open={updateOpen}
              onOpenChange={setUpdateOpen}
              accountId={account.id}
              imapUsername={account.imapUsername}
              onUpdated={refetch}
            />
          </div>
        )}
      </main>
    </div>
  )
}
