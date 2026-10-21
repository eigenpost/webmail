/**
 * The signed-in user's trusted senders (spec 017 FR-008): mail from them renders with
 * remote content allowed. `TrustedSendersProvider` (trusted-senders-provider.tsx) holds
 * the list, fetched once per session when first used and again after each change.
 */
import { createContext, useContext, useEffect } from 'react'
import type { TrustedSender } from '@/lib/api-types'

export type TrustedSendersState =
  | { status: 'loading' }
  | { status: 'error' }
  | { status: 'ready'; senders: TrustedSender[] }

export interface TrustedSendersValue {
  state: TrustedSendersState
  /** Fetches the list the first time; later calls do nothing. */
  load: () => void
  /** Fetches the list again. */
  reload: () => void
  /** POSTs the (lower-cased) address; rejects with the request's error. */
  trust: (address: string) => Promise<void>
  /** DELETEs the address; rejects with the request's error. */
  untrust: (address: string) => Promise<void>
}

export const TrustedSendersContext = createContext<TrustedSendersValue | null>(null)

/** The list, loading it on first use. */
export function useTrustedSenders(): TrustedSendersValue {
  const value = useContext(TrustedSendersContext)
  if (value === null) {
    throw new Error('useTrustedSenders must be used within a TrustedSendersProvider')
  }
  const { load } = value
  useEffect(() => load(), [load])
  return value
}

/** Whether `address` (lower-cased) is in a loaded list. */
export function isTrusted(state: TrustedSendersState, address: string | null): boolean {
  return address !== null && state.status === 'ready' && state.senders.some((sender) => sender.address === address)
}
