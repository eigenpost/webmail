/**
 * How the account switcher changes account. `MailboxView` provides a
 * `requestAccountSwitch` that asks "Discard draft?" first when compose has content
 * (spec 012 US2, research R2); outside a mailbox the switch is immediate.
 */
import { createContext, useContext } from 'react'
import { useSession } from '@/hooks/use-session'

/** Render as the provider: `<AccountSwitchContext value={requestAccountSwitch}>`. */
export const AccountSwitchContext = createContext<((id: string) => void) | null>(null)

export function useAccountSwitch(): { requestAccountSwitch: (id: string) => void } {
  const provided = useContext(AccountSwitchContext)
  const { setActiveAccountId } = useSession()
  return { requestAccountSwitch: provided ?? setActiveAccountId }
}
