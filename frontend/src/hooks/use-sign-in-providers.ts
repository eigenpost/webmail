/**
 * The providers a sign-in form can offer, and which of them a typed address belongs to.
 *
 * `useSignInProviders` loads the configured providers once. `useProviderMatch` answers at once
 * from the known domains (gmail.com, outlook.com…), and otherwise asks the backend after typing
 * pauses, since a company domain is only recognised by where its mail goes. A newer address
 * aborts the older question, so a late answer never lands on a different address.
 */
import { useEffect, useState } from 'react'
import { getAuthOptions, matchProvider } from '@/lib/api'
import type { SignInProvider } from '@/lib/api-types'
import { knownDomainProvider, looksLikeAddress } from '@/lib/provider-sign-in'

const MATCH_DELAY_MS = 400

/** `enabled` false (a closed dialog) holds off the request until it's needed. */
export function useSignInProviders(enabled = true): SignInProvider[] {
  const [providers, setProviders] = useState<SignInProvider[]>([])
  const [loaded, setLoaded] = useState(false)
  useEffect(() => {
    if (!enabled || loaded) return
    let cancelled = false
    getAuthOptions()
      .then((options) => {
        if (cancelled) return
        setProviders(options.providers)
        setLoaded(true)
      })
      .catch((err: unknown) => {
        // Without the options the form offers passwords only, as before providers existed.
        console.warn('Could not load the sign-in options', err)
      })
    return () => {
      cancelled = true
    }
  }, [enabled, loaded])
  return providers
}

export function useProviderMatch(email: string, providers: readonly SignInProvider[]): SignInProvider | null {
  const address = email.trim().toLowerCase()
  const known = knownDomainProvider(address)
  const askable = providers.length > 0 && known === null && looksLikeAddress(address)
  // The backend's answer, with the address it was for.
  const [answer, setAnswer] = useState<{ address: string; provider: SignInProvider | null } | null>(null)

  useEffect(() => {
    if (!askable) return
    const controller = new AbortController()
    const timer = window.setTimeout(() => {
      matchProvider(address, controller.signal)
        .then((provider) => {
          if (!controller.signal.aborted) setAnswer({ address, provider })
        })
        .catch((err: unknown) => {
          if (controller.signal.aborted) return
          // No answer leaves the password field: the person can still sign in that way.
          console.warn('Could not match the address to a provider', err)
          setAnswer({ address, provider: null })
        })
    }, MATCH_DELAY_MS)
    return () => {
      window.clearTimeout(timer)
      controller.abort()
    }
  }, [address, askable])

  const provider = known ?? (askable && answer?.address === address ? answer.provider : null)
  return provider !== null && providers.includes(provider) ? provider : null
}
