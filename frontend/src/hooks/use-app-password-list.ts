import { useEffect, useState } from 'react'
import type { AppPasswordList } from '@eigenpost/api/types'
import { listAppPasswords } from '@/lib/api'

/**
 * A mailbox's app passwords for a place that only offers making them: whether it can have them and
 * the names in use. `null` until the server says; `failed` when it couldn't be asked.
 */
export function useAppPasswordList(accountId: string, version = 0): AppPasswordList | 'failed' | null {
  const [answer, setAnswer] = useState<{ for: string; list: AppPasswordList | 'failed' } | null>(null)
  useEffect(() => {
    let live = true
    listAppPasswords(accountId).then(
      (list) => {
        if (live) setAnswer({ for: accountId, list })
      },
      (err: unknown) => {
        console.warn('Could not load the app passwords', err)
        if (live) setAnswer({ for: accountId, list: 'failed' })
      },
    )
    return () => {
      live = false
    }
  }, [accountId, version])
  return answer !== null && answer.for === accountId ? answer.list : null
}
