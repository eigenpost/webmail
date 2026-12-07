/** How setup reads a failed call. */
import { ApiError } from '@eigenpost/api'
import { t, type TranslationKey } from '@/i18n'

/**
 * Setup finished meanwhile, in another tab or by someone else: `409 setup_done`, or a setup route
 * answering `404 not_found` because it is no longer needed.
 */
export function isSetupOver(err: unknown): boolean {
  return err instanceof ApiError && (err.code === 'setup_done' || (err.status === 404 && err.code === 'not_found'))
}

/** The setup cookie is gone or expired: the code is needed again. */
export function needsCode(err: unknown): boolean {
  return err instanceof ApiError && err.code === 'setup_code_invalid'
}

/** The text for a failed setup call: the server's own words for a refusal, else `fallback`. */
export function setupErrorText(err: unknown, fallback: TranslationKey): string {
  if (err instanceof ApiError && err.status < 500 && err.message) return err.message
  if (err instanceof TypeError) return t('auth.errors.serverUnreachable')
  return t(fallback)
}

/** Why a setup code wasn't taken. */
export function codeErrorText(err: unknown): string {
  return needsCode(err) ? t('admin.setup.code.wrong') : setupErrorText(err, 'admin.setup.code.failed')
}
