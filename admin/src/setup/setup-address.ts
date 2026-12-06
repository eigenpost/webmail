import { useEffect, useState } from 'react'
import { listAccounts } from '@eigenpost/api'

/**
 * The administrator's address: the one just typed, or after a reload the signed-in person's primary
 * account's. `null` until known; `''` when it can't be found.
 */
export function useAdministratorAddress(known: string | null): string | null {
  const [loaded, setLoaded] = useState<string | null>(null)
  useEffect(() => {
    if (known !== null) return
    let cancelled = false
    listAccounts()
      .then((accounts) => {
        const primary = accounts.find((account) => account.isPrimary) ?? accounts[0]
        if (!cancelled) setLoaded(primary?.address ?? primary?.imapUsername ?? '')
      })
      .catch((err: unknown) => {
        console.warn('Could not load the administrator address', err)
        if (!cancelled) setLoaded('')
      })
    return () => {
      cancelled = true
    }
  }, [known])
  return known ?? loaded
}
