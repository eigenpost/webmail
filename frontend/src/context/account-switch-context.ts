/**
 * How the tab's account is chosen and changed. `MailboxView` provides a
 * `requestAccountSwitch` that saves open drafts first; outside a mailbox the switch is
 * immediate. Either way the session's `setActiveAccountId` records the tab's account.
 */
import { createContext, useContext, useEffect } from 'react'
import type { AccountListItem } from '@eigenpost/api/types'
import { useSession } from '@/hooks/use-session'

/** Render as the provider: `<AccountSwitchContext value={requestAccountSwitch}>`. */
export const AccountSwitchContext = createContext<((id: string) => void) | null>(null)

export function useAccountSwitch(): { requestAccountSwitch: (id: string) => void } {
  const provided = useContext(AccountSwitchContext)
  const { setActiveAccountId } = useSession()
  return { requestAccountSwitch: provided ?? setActiveAccountId }
}

/**
 * Once `accounts` is known, gives the tab an account when it has none or its account is gone: the tab's
 * saved one, else the device's last-used, else the primary. Returns the tab's account once it is one of
 * `accounts`, else `null`.
 */
export function useTabAccount(accounts: AccountListItem[] | null): string | null {
  const { activeAccountId, adoptAccounts } = useSession()
  const settled = accounts?.some((account) => account.id === activeAccountId) ?? false

  useEffect(() => {
    if (accounts === null || settled) return
    const primary = accounts.find((account) => account.isPrimary) ?? accounts[0]
    adoptAccounts(
      accounts.map((account) => account.id),
      primary?.id ?? null,
    )
  }, [accounts, settled, adoptAccounts])

  return settled ? activeAccountId : null
}
