import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { useOffline } from '@/context/connection-context'
import { listTrustedSenders, trustSender, untrustSender } from '@/lib/api'
import {
  TrustedSendersContext,
  type TrustedSendersState,
  type TrustedSendersValue,
} from '@/context/trusted-senders-context'

/** Holds one signed-in user's trusted senders; key it by user so signing in as someone
 * else starts empty. */
export function TrustedSendersProvider({ children }: { children: ReactNode }) {
  const [state, setState] = useState<TrustedSendersState>({ status: 'loading' })
  const started = useRef(false)
  // Only the latest fetch writes the list (a change refetches; an older answer may
  // predate it).
  const generation = useRef(0)

  const fetchList = useCallback(() => {
    started.current = true
    setState((current) => (current.status === 'error' ? { status: 'loading' } : current))
    generation.current += 1
    const mine = generation.current
    listTrustedSenders().then(
      (senders) => {
        if (mine === generation.current) setState({ status: 'ready', senders })
      },
      (err: unknown) => {
        if (mine !== generation.current) return
        console.warn('Loading trusted senders failed', err)
        // A refetch that fails keeps the list already shown.
        setState((current) => (current.status === 'ready' ? current : { status: 'error' }))
      },
    )
  }, [])

  const load = useCallback(() => {
    if (!started.current) fetchList()
  }, [fetchList])

  // A list asked for while offline failed; coming back asks again.
  const offline = useOffline()
  const wasOffline = useRef(offline)
  useEffect(() => {
    const back = wasOffline.current && !offline
    wasOffline.current = offline
    if (back && started.current) fetchList()
  }, [offline, fetchList])

  const trust = useCallback(
    async (address: string) => {
      const lower = address.toLowerCase()
      await trustSender(lower)
      generation.current += 1
      setState((current) =>
        current.status !== 'ready' || current.senders.some((sender) => sender.address === lower)
          ? current
          : { status: 'ready', senders: [...current.senders, { address: lower, createdAt: new Date().toISOString() }] },
      )
      fetchList()
    },
    [fetchList],
  )

  const untrust = useCallback(
    async (address: string) => {
      await untrustSender(address)
      generation.current += 1
      setState((current) =>
        current.status === 'ready'
          ? { status: 'ready', senders: current.senders.filter((sender) => sender.address !== address) }
          : current,
      )
      fetchList()
    },
    [fetchList],
  )

  const value = useMemo<TrustedSendersValue>(
    () => ({ state, load, reload: fetchList, trust, untrust }),
    [state, load, fetchList, trust, untrust],
  )

  return <TrustedSendersContext.Provider value={value}>{children}</TrustedSendersContext.Provider>
}
