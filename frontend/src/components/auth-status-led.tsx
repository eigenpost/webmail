import { cn } from '@/lib/utils'

export type AuthStatus = 'idle' | 'busy' | 'error'

export interface AuthStatusLedProps {
  status: AuthStatus
}

/** The buzzer's indicator light — see DESIGN.md's "Auth Status LED" entry. */
export function AuthStatusLed({ status }: AuthStatusLedProps) {
  return (
    <span
      aria-hidden="true"
      className={cn(
        'auth-led',
        status === 'busy' && 'auth-led-busy',
        status === 'error' && 'auth-led-error',
      )}
    />
  )
}
