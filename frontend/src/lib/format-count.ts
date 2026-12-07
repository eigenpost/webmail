import { t } from '@/i18n'
import { formatLocale } from '@eigenpost/i18n/format-date'

/** One per locale; built on first use, because the language can change while the page is open. */
const formats = new Map<string, Intl.NumberFormat>()

/** "1,234", in the active language's digits and grouping. */
export function formatCount(count: number): string {
  const locale = formatLocale()
  let format = formats.get(locale)
  if (!format) {
    format = new Intl.NumberFormat(locale)
    formats.set(locale, format)
  }
  return format.format(count)
}

/** "1 message" / "1,234 messages". */
export function formatMessages(count: number): string {
  return t('common.messages', { count })
}
