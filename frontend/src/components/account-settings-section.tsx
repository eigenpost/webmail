/**
 * `AccountSettingsSection` is the Accounts section of Settings (`settings-view.tsx`):
 * every account with its primary/active/needs-update badges (FR-009), and Add account.
 * A row expands in place at `/settings/accounts/:accountId` (spec 020 R10; the sidebar's
 * account card links there, and the old `/accounts/:id` redirects there) to Switch to,
 * Update password, Remove and the account's signature (spec 021).
 *
 * Removal: never for the primary account (FR-012; the backend also refuses with
 * `primary_account_immutable`), and removing the active account switches to the
 * primary one (FR-013). A failed removal goes to the bottom message (spec 014).
 */
import { useState } from 'react'
import { useNavigate, useParams } from 'react-router'
import { ChevronDownIcon } from 'lucide-react'
import { AddAccountDialog } from '@/components/add-account-dialog'
import { CredentialUpdateDialog } from '@/components/credential-update-dialog'
import { SignatureEditor } from '@/components/signature-editor'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { useNotify } from '@/context/notify-context'
import { useAccounts } from '@/hooks/use-accounts'
import { useSession } from '@/hooks/use-session'
import { accountAddress } from '@/lib/account-address'
import { ApiError, removeAccount } from '@/lib/api'
import type { AccountListItem } from '@/lib/api-types'
import { cn } from '@/lib/utils'

export function AccountSettingsSection() {
  const { accountId: expandedId = null } = useParams()
  const [addOpen, setAddOpen] = useState(false)
  const { data: accounts, loading, error, refetch } = useAccounts()
  const { activeAccountId, setActiveAccountId } = useSession()
  const navigate = useNavigate()

  /** Expands `id`'s row, or with `null` collapses it, in place of this entry. */
  function expand(id: string | null) {
    navigate(id === null ? '/settings/accounts' : `/settings/accounts/${encodeURIComponent(id)}`, { replace: true })
  }

  return (
    <div className="flex flex-col gap-4">
      <header>
        <h2 className="text-lg font-semibold">Accounts</h2>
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
          {accounts.map((account) => (
            <AccountRow
              key={account.id}
              account={account}
              accounts={accounts}
              isActive={activeAccountId === account.id}
              expanded={expandedId === account.id}
              onToggle={() => expand(expandedId === account.id ? null : account.id)}
              onSwitch={() => setActiveAccountId(account.id)}
              onUpdated={refetch}
              onRemoved={(primaryId) => {
                if (activeAccountId === account.id) setActiveAccountId(primaryId)
                refetch()
                expand(null)
              }}
            />
          ))}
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

interface AccountRowProps {
  account: AccountListItem
  accounts: AccountListItem[]
  isActive: boolean
  expanded: boolean
  onToggle: () => void
  onSwitch: () => void
  onUpdated: () => void
  /** The account is gone; `primaryId` is the account to switch to if it was active. */
  onRemoved: (primaryId: string | null) => void
}

function AccountRow({ account, accounts, isActive, expanded, onToggle, onSwitch, onUpdated, onRemoved }: AccountRowProps) {
  const notify = useNotify()
  const [removing, setRemoving] = useState(false)
  const [updateOpen, setUpdateOpen] = useState(false)
  const panelId = `account-${account.id}-actions`

  async function handleRemove() {
    const startedAt = Date.now()
    setRemoving(true)
    try {
      await removeAccount(account.id)
      const primary = accounts.find((a) => a.isPrimary && a.id !== account.id)
      onRemoved(primary?.id ?? null)
    } catch (err) {
      notify({
        tone: 'danger',
        text: err instanceof ApiError && err.message ? err.message : 'Could not remove this account',
        startedAt,
      })
      setRemoving(false)
    }
  }

  return (
    <li className="rounded-lg border text-sm">
      <button
        type="button"
        onClick={onToggle}
        aria-expanded={expanded}
        aria-controls={panelId}
        className="flex w-full items-center gap-1.5 rounded-lg p-3 text-left hover:bg-muted/50"
      >
        <span className="flex min-w-0 flex-1 flex-wrap items-center gap-1.5">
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
        </span>
        <ChevronDownIcon
          aria-hidden
          className={cn('size-4 shrink-0 text-muted-foreground transition-transform', expanded && 'rotate-180')}
        />
      </button>

      {expanded && (
        <div id={panelId} className="flex flex-wrap gap-2 border-t p-3">
          {!isActive && (
            <Button type="button" variant="outline" size="sm" onClick={onSwitch}>
              Switch to
            </Button>
          )}
          <Button type="button" variant="outline" size="sm" onClick={() => setUpdateOpen(true)}>
            Update password
          </Button>
          {!account.isPrimary && (
            <Button type="button" variant="destructive" size="sm" disabled={removing} onClick={() => void handleRemove()}>
              {removing ? 'Removing…' : 'Remove'}
            </Button>
          )}
          <div className="mt-2 w-full">
            <SignatureEditor account={account} onSaved={onUpdated} />
          </div>
        </div>
      )}

      <CredentialUpdateDialog
        open={updateOpen}
        onOpenChange={setUpdateOpen}
        accountId={account.id}
        imapUsername={account.imapUsername}
        onUpdated={onUpdated}
      />
    </li>
  )
}
