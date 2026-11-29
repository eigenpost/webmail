/** "Continue with Google" and "Continue with Microsoft"; a press starts that provider's flow. */
import type { ComponentProps } from 'react'
import { Button } from '@/components/ui/button'
import { useT } from '@/i18n'
import type { ProviderIntent, SignInProvider } from '@/lib/api-types'
import { startProviderFlow } from '@/lib/provider-sign-in'

function GoogleMark() {
  return (
    <svg viewBox="0 0 24 24" aria-hidden="true" fill="currentColor">
      <path d="M12.48 10.92v3.28h7.84c-.24 1.84-.853 3.187-1.787 4.133-1.147 1.147-2.933 2.4-6.053 2.4-4.827 0-8.6-3.893-8.6-8.72s3.773-8.72 8.6-8.72c2.6 0 4.507 1.027 5.907 2.347l2.307-2.307C18.747 1.44 16.133 0 12.48 0 5.867 0 .307 5.387.307 12s5.56 12 12.173 12c3.573 0 6.267-1.173 8.373-3.36 2.16-2.16 2.84-5.213 2.84-7.667 0-.76-.053-1.467-.173-2.053H12.48z" />
    </svg>
  )
}

function MicrosoftMark() {
  return (
    <svg viewBox="0 0 24 24" aria-hidden="true" fill="currentColor">
      <path d="M1 1h10.5v10.5H1zM12.5 1H23v10.5H12.5zM1 12.5h10.5V23H1zM12.5 12.5H23V23H12.5z" />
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
}

export function ProviderButton({ provider, intent, email, account, variant = 'outline', ...props }: ProviderButtonProps) {
  const t = useT()
  return (
    <Button
      type="button"
      variant={variant}
      {...props}
      onClick={() => startProviderFlow(provider, { intent, email, account })}
    >
      {provider === 'google' ? <GoogleMark /> : <MicrosoftMark />}
      {provider === 'google' ? t('auth.provider.continueGoogle') : t('auth.provider.continueMicrosoft')}
    </Button>
  )
}

export interface ProviderButtonsProps {
  providers: readonly SignInProvider[]
  intent: ProviderIntent
  email?: string
  disabled?: boolean
}

/** One full-width button per configured provider, under an "or" line. Nothing when none is. */
export function ProviderButtons({ providers, intent, email, disabled }: ProviderButtonsProps) {
  const t = useT()
  if (providers.length === 0) return null
  return (
    <div className="flex flex-col gap-3">
      <div className="flex items-center gap-3 text-xs text-muted-foreground">
        <span className="h-px flex-1 bg-border" />
        {t('auth.provider.or')}
        <span className="h-px flex-1 bg-border" />
      </div>
      {providers.map((provider) => (
        <ProviderButton
          key={provider}
          provider={provider}
          intent={intent}
          email={email}
          disabled={disabled}
          className="w-full"
        />
      ))}
    </div>
  )
}
