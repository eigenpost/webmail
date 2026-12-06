/**
 * The REST client (`@eigenpost/api`) as the webmail uses it: every request also feeds the webmail's
 * background fetching, its offline record and the signed-in brand. Code and tests import the client
 * from here, so `vi.mock('@/lib/api')` replaces it in one place.
 */
import { setRequestHooks } from '@eigenpost/api'
import { setSignedInBrand } from '@eigenpost/session/brand'
import { beginAsking } from '@/lib/mail-cache/request-activity'
import { noteAnswer } from '@/lib/offline-session'

setRequestHooks({
  onMailRequest: beginAsking,
  onAnswer: noteAnswer,
  onSession: (session) => setSignedInBrand(session.brand ?? null),
})

export * from '@eigenpost/api'
