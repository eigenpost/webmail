/**
 * The providers a sign-in form can offer, and which of them a typed address belongs to.
 *
 * `useSignInProviders` loads the sign-in options once. `useProviderMatch` answers at once
 * from the known domains (gmail.com, outlook.com…), and otherwise asks the backend after typing
 * pauses, since a company domain is only recognised by where its mail goes. A newer address
 * aborts the older question, so a late answer never lands on a different address.
 */
import { useEffect, useState } from 'react'
import { getAuthOptions, matchProvider } from '@eigenpost/api'
import type { AuthOptions, SignInProvider } from '@eigenpost/api/types'
import { knownDomainProvider, looksLikeAddress } from './provider-sign-in'

const MATCH_DELAY_MS = 400

const NO_PROVIDERS: AuthOptions = { forgotPassword: false, providers: [], signIn: [], addAccount: [], turnstile: null, passkeys: false }

/**
 * The sign-in options for this host: the providers set up here, and those that may sign in or be
 * added. Null until known. `enabled` false (a closed dialog) holds off the request until it's needed.
 */
export function useSignInProviders(enabled = true): AuthOptions | null {
  const [options, setOptions] = useState<AuthOptions | null>(null)
  useEffect(() => {
    if (!enabled || options !== null) return
    let cancelled = false
    getAuthOptions()
      .then((answer) => {
        if (!cancelled) setOptions(answer)
      })
      .catch((err: unknown) => {
        // Without the options no provider can be offered; the password still works.
        console.warn('Could not load the sign-in options', err)
        if (!cancelled) setOptions(NO_PROVIDERS)
      })
    return () => {
      cancelled = true
    }
  }, [enabled, options])
  return options
}

/** The provider an address belongs to, and whether it's set up here. */
export interface AddressProvider {
  provider: SignInProvider
  configured: boolean
}

export function useProviderMatch(email: string, providers: readonly SignInProvider[] | null): AddressProvider | null {
  const address = email.trim().toLowerCase()
  const known = knownDomainProvider(address)
  // With nothing set up, an answer changes nothing on the form: no request.
  const askable = providers !== null && providers.length > 0 && known === null && looksLikeAddress(address)
  // The backend's answer, with the address it was for.
  const [answer, setAnswer] = useState<{ address: string; match: AddressProvider | null } | null>(null)

  useEffect(() => {
    if (!askable) return
    const controller = new AbortController()
    const timer = window.setTimeout(() => {
      matchProvider(address, controller.signal)
        .then((result) => {
          if (controller.signal.aborted) return
          setAnswer({ address, match: result.provider === null ? null : { provider: result.provider, configured: result.configured } })
        })
        .catch((err: unknown) => {
          if (controller.signal.aborted) return
          // No answer leaves the password field: the person can still sign in that way.
          console.warn('Could not match the address to a provider', err)
          setAnswer({ address, match: null })
        })
    }, MATCH_DELAY_MS)
    return () => {
      window.clearTimeout(timer)
      controller.abort()
    }
  }, [address, askable])

  if (known !== null) return { provider: known, configured: providers?.includes(known) ?? false }
  return askable && answer?.address === address ? answer.match : null
}
