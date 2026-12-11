import type { VerifiedStep } from '@/components/verify-dialog'
import { ApiError } from '@/lib/api'
import { t } from '@/i18n'

/** A step's failures that mean "verify again" rather than "fix this field"; true when it asked again. */
export function needsReverifying(err: unknown, step: VerifiedStep): boolean {
  if (!(err instanceof ApiError)) return false
  if (err.code === 'verification_required') {
    step.reverify(t('settings.security.verifyAgain'))
    return true
  }
  if (err.code === 'password_needed') {
    step.reverify(t('settings.security.passwordNeeded'), 'password')
    return true
  }
  return false
}
