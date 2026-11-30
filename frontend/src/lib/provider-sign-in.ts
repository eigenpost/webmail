/**
 * Provider sign-in on the client: recognising an address by its domain while it is typed, and the
 * words for the codes a provider flow comes back with. The backend has the last word on which
 * provider an address belongs to (it also looks at the domain's MX hosts); this list only lets the
 * button show without waiting for it.
 */
import { t } from '@/i18n'
import { providerStartUrl } from '@/lib/api'
import type { ProviderIntent, SignInProvider } from '@imapio/api/types'

/** Every provider Imapio can sign in through, in the order their buttons show. */
export const SIGN_IN_PROVIDERS: readonly SignInProvider[] = ['google', 'microsoft']

// Microsoft's consumer domains come in many country forms (hotmail.co.uk, live.nl).
const COUNTRY_FORM = String.raw`(?:com|[a-z]{2}|co\.[a-z]{2}|com\.[a-z]{2})`
const MICROSOFT_DOMAIN = new RegExp(`^(?:outlook|hotmail|live)\\.${COUNTRY_FORM}$`)
const GOOGLE_DOMAINS = new Set(['gmail.com', 'googlemail.com'])
const MICROSOFT_DOMAINS = new Set(['msn.com'])

/** The provider whose own domain this address is at, or null (a company domain, or not an address). */
export function knownDomainProvider(email: string): SignInProvider | null {
  const address = email.trim().toLowerCase()
  const at = address.lastIndexOf('@')
  if (at <= 0 || at === address.length - 1) return null
  const domain = address.slice(at + 1)
  if (GOOGLE_DOMAINS.has(domain)) return 'google'
  if (MICROSOFT_DOMAINS.has(domain) || MICROSOFT_DOMAIN.test(domain)) return 'microsoft'
  return null
}

/** Whether the text is worth asking the backend about: something@domain.tld. */
export function looksLikeAddress(email: string): boolean {
  return /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email.trim())
}

/**
 * The message for a `?error=` code from a provider flow, or null for none (`cancelled`: the person
 * chose to stop, so there's nothing to tell them).
 */
export function providerErrorText(code: string): string | null {
  switch (code) {
    case 'cancelled':
      return null
    case 'scope_missing':
      return t('auth.provider.scopeMissing')
    case 'invalid_credentials':
      return t('auth.provider.refused')
    case 'wrong_address':
      return t('auth.provider.wrongAddress')
    case 'account_exists':
      return t('auth.provider.accountExists')
    case 'account_mismatch':
      return t('auth.provider.accountMismatch')
    case 'imap_unavailable':
      return t('auth.errors.serverUnreachable')
    case 'provider_unavailable':
      return t('auth.provider.unavailable')
    case 'expired':
      return t('auth.provider.expired')
    case 'too_many_attempts':
      return t('auth.errors.tooManyAttemptsWait')
    default:
      return t('auth.errors.signInFailed')
  }
}

/**
 * Leaves the app for the provider, as a full page load to the backend's start route: it sets the
 * flow cookie and redirects to another site, which a fetch couldn't follow.
 */
export function startProviderFlow(
  provider: SignInProvider,
  params: { intent: ProviderIntent; email?: string; account?: string },
): void {
  window.location.assign(providerStartUrl(provider, params))
}

/** The provider an account signs in through, or null for a password account. */
export function accountProvider(account: { signIn?: string }): SignInProvider | null {
  return account.signIn === 'google' || account.signIn === 'microsoft' ? account.signIn : null
}

/** "Managed at Google": why a provider account can't change something here. */
export function managedAtText(provider: SignInProvider, translate: typeof t = t): string {
  return provider === 'google' ? translate('settings.managedAt.google') : translate('settings.managedAt.microsoft')
}

/**
 * Why filters or auto-reply can't be set for this account here, or null when they can: managed at
 * the provider, or not offered by the account's mail server.
 */
export function featureOffText(
  account: { signIn?: string; features?: { filters: boolean; autoReply: boolean; reason?: string } },
  feature: 'filters' | 'autoReply',
  translate: typeof t = t,
): string | null {
  if (account.features?.[feature] !== false) return null
  const provider = accountProvider(account)
  if (provider !== null) return managedAtText(provider, translate)
  if (account.features.reason === 'server') return translate('settings.notOnServer')
  return null
}
