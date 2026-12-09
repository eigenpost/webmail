/**
 * Why an address is suppressed, in words, from the reply the mail server kept: mox writes "delivery
 * failure from queue with smtp code 550, enhanced code "1.1"", other servers a reply line such as
 * "550 5.1.1 user unknown". The enhanced code says most; the reply code and a few common phrases fill in.
 */
import type { SuppressedAddress } from '@eigenpost/api/types'
import type { TranslationKey } from '@/i18n'

/** By an enhanced status code's subject and detail ("1.1" of "5.1.1"). */
const BY_ENHANCED: Record<string, TranslationKey> = {
  '1.1': 'admin.suppressed.reason.unknownUser',
  '1.2': 'admin.suppressed.reason.noDomain',
  '1.3': 'admin.suppressed.reason.badAddress',
  '1.6': 'admin.suppressed.reason.moved',
  '1.10': 'admin.suppressed.reason.noMail',
  '2.1': 'admin.suppressed.reason.mailboxOff',
  '2.2': 'admin.suppressed.reason.full',
  '2.3': 'admin.suppressed.reason.tooLarge',
  '3.4': 'admin.suppressed.reason.tooLarge',
  '4.4': 'admin.suppressed.reason.noDomain',
}

/** By the reply code, when no enhanced code says more. */
const BY_CODE: Record<number, TranslationKey> = {
  521: 'admin.suppressed.reason.noMail',
  550: 'admin.suppressed.reason.unavailable',
  551: 'admin.suppressed.reason.moved',
  552: 'admin.suppressed.reason.full',
  553: 'admin.suppressed.reason.badAddress',
  556: 'admin.suppressed.reason.noMail',
}

/** Phrases servers write in place of codes. */
const BY_PHRASE: ReadonlyArray<[RegExp, TranslationKey]> = [
  [/user unknown|unknown user|no such user|does not exist|doesn't exist|no mailbox|recipient (address )?rejected|invalid recipient/i, 'admin.suppressed.reason.unknownUser'],
  [/domain not found|host not found|nxdomain|no mx|unrouteable|unroutable/i, 'admin.suppressed.reason.noDomain'],
  [/quota|mailbox (is )?full|over ?quota|insufficient storage/i, 'admin.suppressed.reason.full'],
  [/too (large|big)|size limit|message size/i, 'admin.suppressed.reason.tooLarge'],
  [/complain|abuse report|feedback report/i, 'admin.suppressed.reason.complaint'],
  [/spam|block ?list|blacklist|blocked|policy|reputation/i, 'admin.suppressed.reason.refused'],
  [/consecutive failures/i, 'admin.suppressed.reason.repeated'],
]

/** The reason as a phrase key, from the most precise clue in the reply. */
export function suppressedReason(item: SuppressedAddress): TranslationKey {
  // Added by hand, the reason is the administrator's own words, shown under it as typed.
  if (item.manual) return 'admin.suppressed.manual'
  const reply = item.reason.trim()
  if (reply === '') return 'admin.suppressed.reason.unknown'
  // mox quotes the short form ("1.1"); a reply line carries the full one ("5.1.1").
  const enhanced = /enhanced code "(\d{1,3}\.\d{1,3})"/.exec(reply)?.[1] ?? /\b[245]\.(\d{1,3}\.\d{1,3})\b/.exec(reply)?.[1]
  if (enhanced !== undefined) {
    const known = BY_ENHANCED[enhanced]
    if (known !== undefined) return known
    if (enhanced.startsWith('7.')) return 'admin.suppressed.reason.refused'
  }
  for (const [pattern, key] of BY_PHRASE) if (pattern.test(reply)) return key
  const code = Number(/smtp code (\d{3})/.exec(reply)?.[1] ?? /^(\d{3})\b/.exec(reply)?.[1])
  const byCode = BY_CODE[code]
  if (byCode !== undefined) return byCode
  return code >= 500 && code < 600 ? 'admin.suppressed.reason.refused' : 'admin.suppressed.reason.unknown'
}
