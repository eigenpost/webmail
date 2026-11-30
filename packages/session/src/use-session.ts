/**
 * `useSession` reads the session from `SessionContext`. Throws outside a `SessionProvider`: a wiring
 * mistake fails loud rather than reading `undefined`.
 */
import { useContext } from 'react'
import { SessionContext, type SessionContextValue } from './session-state'

export function useSession(): SessionContextValue {
  const context = useContext(SessionContext)
  if (context === undefined) {
    throw new Error('useSession must be used within a SessionProvider')
  }
  return context
}
