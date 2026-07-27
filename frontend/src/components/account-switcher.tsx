/**
 * `AccountSwitcher` is a small trigger (mailbox header placement) that owns a `Sheet`
 * listing the caller's Mail Accounts, mirroring `filters-button.tsx`'s
 * trigger-owns-panel-state pattern. Renders primary/active indicators (FR-009),
 * switches `session-context.tsx`'s `activeAccountId` (FR-011), and disables the
 * remove action for the primary account (FR-012, enforced client-side in addition to
 * the backend's own `primary_account_immutable` rejection). If the account currently
 * being viewed is removed, the active account resets to the primary account's id
 * (FR-013). Any account flagged `credentialStatus: 'needs_update'` renders a distinct
 * "needs update" badge (FR-014) alongside an "Update credentials" action that opens
 * `credential-update-dialog.tsx` scoped to that account; a successful update refetches
 * the list so the flag clears immediately (FR-015).
 *
 * Note: `activeAccountId`'s initial "primary account" selection is owned by
 * `App.tsx`'s `MailboxView` (it gates rendering of this component's mount point on a
 * non-null id in the first place), not by this component.
 */
import { useState } from 'react'
import { Button } from '@/components/ui/button'
import { AddAccountDialog } from '@/components/add-account-dialog'
import { CredentialUpdateDialog } from '@/components/credential-update-dialog'
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { useAccounts } from '@/hooks/use-accounts'
import { useSession } from '@/hooks/use-session'
import { ApiError, removeAccount } from '@/lib/api'

export function AccountSwitcher() {
  const [open, setOpen] = useState(false)
  const [addOpen, setAddOpen] = useState(false)
  const [removingId, setRemovingId] = useState<string | null>(null)
  const [removeError, setRemoveError] = useState<string | null>(null)
  const [updateTarget, setUpdateTarget] = useState<{ id: string; imapUsername: string } | null>(null)
  const { data: accounts, loading, error, refetch } = useAccounts()
  const { activeAccountId, setActiveAccountId } = useSession()

  function handleSwitch(accountId: string) {
    setActiveAccountId(accountId)
  }

  async function handleRemove(accountId: string) {
    setRemoveError(null)
    setRemovingId(accountId)
    try {
      await removeAccount(accountId)
      if (activeAccountId === accountId) {
        // FR-013: automatically switch the view to the primary account.
        const primary = accounts?.find((account) => account.isPrimary && account.id !== accountId)
        setActiveAccountId(primary?.id ?? null)
      }
      refetch()
    } catch (err) {
      setRemoveError(
        err instanceof ApiError ? err.message : 'Could not remove this account. Please try again.',
      )
    } finally {
      setRemovingId(null)
    }
  }

  return (
    <>
      <Button type="button" variant="outline" onClick={() => setOpen(true)}>
        Accounts
      </Button>
      <Sheet open={open} onOpenChange={setOpen}>
        <SheetContent side="right" className="w-full sm:max-w-md">
          <SheetHeader>
            <SheetTitle>Accounts</SheetTitle>
            <SheetDescription>Switch between or manage your mail accounts.</SheetDescription>
          </SheetHeader>

          <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto px-4 pb-4">
            {loading && <p className="text-sm text-muted-foreground">Loading…</p>}

            {error && (
              <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
                {error.message}
              </div>
            )}

            {removeError && (
              <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
                {removeError}
              </div>
            )}

            {accounts && (
              <ul className="flex flex-col gap-1">
                {accounts.map((account) => {
                  const isActive = activeAccountId === account.id
                  return (
                    <li
                      key={account.id}
                      className="flex items-center justify-between gap-2 rounded-lg px-2 py-1.5 text-sm hover:bg-muted"
                    >
                      <button
                        type="button"
                        onClick={() => handleSwitch(account.id)}
                        aria-current={isActive}
                        className="flex flex-1 items-center gap-2 text-left"
                      >
                        <span>{account.imapUsername}</span>
                        {account.isPrimary && (
                          <span className="rounded bg-primary/10 px-1.5 py-0.5 text-xs text-primary">primary</span>
                        )}
                        {isActive && (
                          <span className="rounded bg-muted-foreground/10 px-1.5 py-0.5 text-xs">active</span>
                        )}
                        {account.credentialStatus === 'needs_update' && (
                          <span className="rounded bg-amber-500/10 px-1.5 py-0.5 text-xs text-amber-700 dark:text-amber-400">
                            needs update
                          </span>
                        )}
                      </button>
                      <div className="flex items-center gap-1">
                        {account.credentialStatus === 'needs_update' && (
                          <Button
                            type="button"
                            variant="outline"
                            size="sm"
                            onClick={() =>
                              setUpdateTarget({ id: account.id, imapUsername: account.imapUsername })
                            }
                          >
                            Update credentials
                          </Button>
                        )}
                        <Button
                          type="button"
                          variant="ghost"
                          size="sm"
                          disabled={account.isPrimary || removingId === account.id}
                          onClick={() => handleRemove(account.id)}
                        >
                          {removingId === account.id ? 'Removing…' : 'Remove'}
                        </Button>
                      </div>
                    </li>
                  )
                })}
                {accounts.length === 0 && (
                  <li className="text-sm text-muted-foreground">No accounts yet.</li>
                )}
              </ul>
            )}

            <Button type="button" variant="outline" onClick={() => setAddOpen(true)}>
              Add account
            </Button>
          </div>
        </SheetContent>
      </Sheet>

      <AddAccountDialog
        open={addOpen}
        onOpenChange={setAddOpen}
        onAdded={(account) => {
          refetch()
          setActiveAccountId(account.id)
        }}
      />

      {updateTarget && (
        <CredentialUpdateDialog
          open={updateTarget !== null}
          onOpenChange={(nextOpen) => {
            if (!nextOpen) setUpdateTarget(null)
          }}
          accountId={updateTarget.id}
          imapUsername={updateTarget.imapUsername}
          onUpdated={refetch}
        />
      )}
    </>
  )
}
