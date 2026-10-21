/**
 * `AccountSettingsSection` is the Accounts section of `/settings` (`settings-view.tsx`)
 * — a clean switch-and-add overview. Quick switching also lives in `nav-user.tsx`'s
 * account menu for one-click access without leaving the mailbox; this section is the
 * fuller list both link back to. Renders primary/active indicators (FR-009) and
 * switches `session-context.tsx`'s `activeAccountId` (FR-011). Updating stale
 * credentials and removing an account both moved to `account-detail-view.tsx`
 * (`/accounts/:id`, reached here via each row's "Manage" link) — a single row is not
 * the place for a destructive action and a credential form; those live on the page
 * dedicated to that one account.
 */
import { useState } from 'react'
import { Link } from 'react-router'
import { AddAccountDialog } from '@/components/add-account-dialog'
import { accountAddress } from '@/lib/account-address'
import { Button, buttonVariants } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { useAccounts } from '@/hooks/use-accounts'
import { useSession } from '@/hooks/use-session'

export function AccountSettingsSection() {
  const [addOpen, setAddOpen] = useState(false)
  const { data: accounts, loading, error, refetch } = useAccounts()
  const { activeAccountId, setActiveAccountId } = useSession()

  return (
    <div className="flex flex-col gap-4">
      <header>
        <h2 className="text-base font-semibold">Accounts</h2>
      </header>

      {loading && (
        <div className="flex max-w-lg flex-col gap-1" role="status">
          <span className="sr-only">Loading accounts…</span>
          {Array.from({ length: 2 }).map((_, i) => (
            <Skeleton key={i} className="h-14 rounded-lg" />
          ))}
        </div>
      )}

      {error && (
        <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
          {error.message}
        </div>
      )}

      {accounts && (
        <ul className="flex max-w-lg flex-col gap-1">
          {accounts.map((account) => {
            const isActive = activeAccountId === account.id
            return (
              <li key={account.id} className="flex items-center gap-1.5 rounded-lg border p-3 text-sm">
                <button
                  type="button"
                  onClick={() => setActiveAccountId(account.id)}
                  aria-current={isActive}
                  className="flex min-w-0 flex-1 flex-wrap items-center gap-1.5 text-left"
                >
                  <span className="min-w-0 break-all">{accountAddress(account)}</span>
                  {account.isPrimary && (
                    <span className="rounded bg-primary/10 px-1.5 py-0.5 text-xs text-primary">primary</span>
                  )}
                  {isActive && <span className="rounded bg-muted-foreground/10 px-1.5 py-0.5 text-xs">active</span>}
                  {account.credentialStatus === 'needs_update' && (
                    <span className="rounded bg-amber-500/10 px-1.5 py-0.5 text-xs whitespace-nowrap text-amber-700 dark:text-amber-400">
                      needs update
                    </span>
                  )}
                </button>
                <Link to={`/accounts/${account.id}`} className={buttonVariants({ variant: 'ghost', size: 'sm' })}>
                  Manage
                </Link>
              </li>
            )
          })}
          {accounts.length === 0 && <li className="text-sm text-muted-foreground">No accounts yet.</li>}
        </ul>
      )}

      <Button type="button" variant="outline" onClick={() => setAddOpen(true)} className="self-start">
        Add account
      </Button>

      <AddAccountDialog
        open={addOpen}
        onOpenChange={setAddOpen}
        onAdded={(account) => {
          refetch()
          setActiveAccountId(account.id)
        }}
      />
    </div>
  )
}
