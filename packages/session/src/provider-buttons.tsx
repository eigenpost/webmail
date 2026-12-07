/**
 * "Continue with Google" and "Continue with Microsoft"; a press starts that provider's flow. Where an
 * account is being added, both show, one that can't be used disabled with the reason; the sign-in page
 * shows only the usable ones, since why one isn't offered is the administrator's business.
 */
import type { ComponentProps } from 'react'
import { Button } from '@eigenpost/ui/components/button'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { useT } from '@eigenpost/i18n'
import type { ProviderIntent, SignInProvider } from '@eigenpost/api/types'
import { SIGN_IN_PROVIDERS, startProviderFlow } from './provider-sign-in'

// The providers' own marks, in their own colours: both providers' sign-in branding rules ask for them,
// and Google checks it when it reviews an app for public use. They're logos, not theme colours.
function GoogleMark() {
  return (
    <svg viewBox="0 0 48 48" aria-hidden="true">
      <path fill="#EA4335" d="M24 9.5c3.54 0 6.71 1.22 9.21 3.6l6.85-6.85C35.9 2.38 30.47 0 24 0 14.62 0 6.51 5.38 2.56 13.22l7.98 6.19C12.43 13.72 17.74 9.5 24 9.5z" />
      <path fill="#4285F4" d="M46.98 24.55c0-1.57-.15-3.09-.38-4.55H24v9.02h12.94c-.58 2.96-2.26 5.48-4.78 7.18l7.73 6c4.51-4.18 7.09-10.36 7.09-17.65z" />
      <path fill="#FBBC05" d="M10.53 28.59c-.48-1.45-.76-2.99-.76-4.59s.27-3.14.76-4.59l-7.98-6.19C.92 16.46 0 20.12 0 24c0 3.88.92 7.54 2.56 10.78l7.97-6.19z" />
      <path fill="#34A853" d="M24 48c6.48 0 11.93-2.13 15.89-5.81l-7.73-6c-2.15 1.45-4.92 2.3-8.16 2.3-6.26 0-11.57-4.22-13.47-9.91l-7.98 6.19C6.51 42.62 14.62 48 24 48z" />
    </svg>
  )
}

function MicrosoftMark() {
  return (
    <svg viewBox="0 0 24 24" aria-hidden="true">
      <path fill="#F25022" d="M1 1h10.5v10.5H1z" />
      <path fill="#7FBA00" d="M12.5 1H23v10.5H12.5z" />
      <path fill="#00A4EF" d="M1 12.5h10.5V23H1z" />
      <path fill="#FFB900" d="M12.5 12.5H23V23H12.5z" />
    </svg>
  )
}

export interface ProviderButtonProps extends Omit<ComponentProps<typeof Button>, 'onClick' | 'children'> {
  provider: SignInProvider
  intent: ProviderIntent
  /** Passed to the provider as the address to sign in with. */
  email?: string
  /** The account to renew or switch (`reauth`, `switch`). */
  account?: string
  /** In place of "Continue with …", e.g. "Sign in again". */
  label?: string
  /** Shown disabled for this reason (focusable, so the reason can be reached). */
  unavailableReason?: string
}

export function ProviderButton({
  provider,
  intent,
  email,
  account,
  label,
  unavailableReason,
  variant = 'outline',
  ...props
}: ProviderButtonProps) {
  const t = useT()
  return (
    <UnavailableIf reason={unavailableReason}>
      <Button
        type="button"
        variant={variant}
        {...props}
        onClick={() => startProviderFlow(provider, { intent, email, account })}
      >
        {provider === 'google' ? <GoogleMark /> : <MicrosoftMark />}
        {label ?? (provider === 'google' ? t('auth.provider.continueGoogle') : t('auth.provider.continueMicrosoft'))}
      </Button>
    </UnavailableIf>
  )
}

export interface ProviderButtonsProps {
  /** Why each provider can't be used here (undefined: it can); null shows nothing, the options aren't known yet. */
  reasonFor: ((provider: SignInProvider) => string | undefined) | null
  intent: ProviderIntent
  email?: string
  disabled?: boolean
  /** Leaves out the providers that can't be used instead of disabling them (the sign-in page). */
  hideUnavailable?: boolean
}

/** The providers' buttons, full width under an "or" line; one that can't be used is disabled or left out. */
export function ProviderButtons({ reasonFor, intent, email, disabled, hideUnavailable = false }: ProviderButtonsProps) {
  const t = useT()
  if (reasonFor === null) return null
  const shown = hideUnavailable ? SIGN_IN_PROVIDERS.filter((provider) => reasonFor(provider) === undefined) : SIGN_IN_PROVIDERS
  if (shown.length === 0) return null
  return (
    <div className="flex flex-col gap-3">
      <div className="flex items-center gap-3 text-xs text-muted-foreground">
        <span className="h-px flex-1 bg-border" />
        {t('auth.provider.or')}
        <span className="h-px flex-1 bg-border" />
      </div>
      {shown.map((provider) => {
        const reason = reasonFor(provider)
        return (
          <div key={provider} className="flex flex-col gap-1">
            <ProviderButton
              provider={provider}
              intent={intent}
              email={email}
              disabled={disabled}
              unavailableReason={reason}
              className="w-full"
            />
            {/* The reason is the button's description already; this is for sighted readers. */}
            {reason !== undefined && (
              <p aria-hidden="true" className="text-center text-xs text-muted-foreground">
                {reason}
              </p>
            )}
          </div>
        )
      })}
    </div>
  )
}
