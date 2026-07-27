/**
 * `useSession` reads the current session state from `SessionContext`
 * (`@/context/session-context`). Throws if used outside a `SessionProvider`, matching
 * the common React context-hook convention (fail loud on a wiring mistake rather than
 * silently returning `undefined`).
 */
import { useContext } from 'react'
import { SessionContext, type SessionContextValue } from '@/context/session-context'

export function useSession(): SessionContextValue {
  const context = useContext(SessionContext)
  if (context === undefined) {
    throw new Error('useSession must be used within a SessionProvider')
  }
  return context
}
