/** The text for a refused calendar change: the server's message, which names the problem. */
import { t } from '@/i18n'
import { ApiError } from '@/lib/api'

export function calendarErrorMessage(err: unknown): string {
  if (err instanceof ApiError && err.code === 'calendar_kept') return t('settings.calendar.kept')
  return err instanceof ApiError && err.message ? err.message : t('settings.shared.somethingWrong')
}
