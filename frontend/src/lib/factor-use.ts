import { createContext } from 'react'

/**
 * Called when a verification used a second factor: an authenticator or recovery code, or a passkey. What shows
 * the factors (a recovery code is used up, the last use changes) reloads them; elsewhere nothing listens.
 */
export const FactorUseContext = createContext<() => void>(() => {})
