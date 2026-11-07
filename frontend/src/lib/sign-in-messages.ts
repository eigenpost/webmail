/**
 * Sign-in copy shared by `LoginForm` and `TwoFactorChallenge` (specs/016-client-sign-in):
 * a 429 `too_many_attempts` at either step reads the same.
 */

/** "Too many attempts. Try again in N minutes.", N from `Retry-After` rounded up; 1 minute without it. */
export function tooManyAttemptsText(retryAfterSeconds: number | undefined): string {
  const minutes = Math.max(1, Math.ceil((retryAfterSeconds ?? 60) / 60))
  return `Too many attempts. Try again in ${minutes} ${minutes === 1 ? 'minute' : 'minutes'}.`
}
