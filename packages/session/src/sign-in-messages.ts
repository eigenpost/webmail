/**
 * Sign-in copy shared by `LoginForm` and `TwoFactorChallenge`:
 * a 429 `too_many_attempts` at either step reads the same.
 */
import { t } from '@eigenpost/i18n'

/** "Too many attempts. Try again in N minutes.", N from `Retry-After` rounded up; 1 minute without it. */
export function tooManyAttemptsText(retryAfterSeconds: number | undefined): string {
  const minutes = Math.max(1, Math.ceil((retryAfterSeconds ?? 60) / 60))
  return t('auth.errors.tooManyAttemptsMinutes', { count: minutes })
}
