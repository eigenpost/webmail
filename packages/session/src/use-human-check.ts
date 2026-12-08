/** The token and load state of a form's `HumanCheck` (see `human-check.tsx`). */
import { useCallback, useRef, useState } from 'react'
import type { HumanCheckHandle, HumanCheckProps } from './human-check'

/** What a form needs to know about its human check. */
export interface HumanCheckState {
  /** The token to send; undefined when the check is off or there is none yet. */
  token: string | undefined
  /** The form can't be sent yet: the check is on and has no token. */
  waiting: boolean
  /** The script or widget failed to load. */
  failed: boolean
  /** Props for `HumanCheck`, besides `siteKey` and `action`. */
  widget: Pick<HumanCheckProps, 'onToken' | 'onLoadFailed' | 'ref'>
  /** Call after every answer from the server: the token is spent. */
  renew: () => void
}

/** The token and load state behind a `HumanCheck`; `siteKey` null means the check is off. */
export function useHumanCheck(siteKey: string | null): HumanCheckState {
  const [token, setToken] = useState<string | null>(null)
  const [failed, setFailed] = useState(false)
  const handle = useRef<HumanCheckHandle>(null)
  const onToken = useCallback((next: string | null) => {
    setToken(next)
    if (next !== null) setFailed(false)
  }, [])
  const onLoadFailed = useCallback(() => setFailed(true), [])
  const renew = useCallback(() => handle.current?.reset(), [])
  const on = siteKey !== null
  return {
    token: on && token !== null ? token : undefined,
    waiting: on && token === null,
    failed: on && failed,
    widget: { onToken, onLoadFailed, ref: handle },
    renew,
  }
}
