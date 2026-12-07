/**
 * Mail services outside this install that people may add as another account, and why one can't be
 * added here: the provider isn't set up, or an administrator turned adding it off.
 */
import { t } from '@/i18n'
import type { AuthOptions, SignInProvider } from '@eigenpost/api/types'

// The services' own names, as the server's `service` codes name them; not translated.
const SERVICE_NAMES: Readonly<Record<string, string>> = {
  google: 'Google',
  microsoft: 'Microsoft',
  yahoo: 'Yahoo',
  icloud: 'iCloud',
  fastmail: 'Fastmail',
  zoho: 'Zoho',
  aol: 'AOL',
  gmx: 'GMX',
}

/** The message for `external_account_off`, naming the service when it is one we know. */
export function externalAccountOffText(service: string | undefined): string {
  const name = service === undefined ? undefined : SERVICE_NAMES[service]
  return name === undefined ? t('auth.provider.externalAccountOff') : t('shell.addAccount.externalOff', { service: name })
}

/** Why `provider` can't be added here, or undefined when it can. */
export function addAccountReason(provider: SignInProvider, options: AuthOptions): string | undefined {
  if (!options.providers.includes(provider)) return t('auth.provider.notSetUp')
  if (!options.addAccount.includes(provider)) return t('shell.addAccount.turnedOff')
  return undefined
}
