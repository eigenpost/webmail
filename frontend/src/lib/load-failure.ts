import { ApiError } from '@/lib/api'
import type { ApiErrorCode } from '@eigenpost/api/types'

/** The code a failed load shows by. A request that got no answer (offline, Eigenpost down) is
 * `fetch`'s `TypeError`: the server is unreachable, as when it answers so itself. */
export function loadFailureCode(err: unknown): ApiErrorCode | undefined {
  if (err instanceof ApiError) return err.code
  return err instanceof TypeError ? 'imap_unavailable' : undefined
}
