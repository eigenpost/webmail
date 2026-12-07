import type { AttendeeStatus } from '@eigenpost/api/types'
import { useT, type TranslationKey } from '@/i18n'

/** Each answer's words, named in full so the catalog checks can find them. */
export const ANSWER_LABELS: Record<AttendeeStatus, TranslationKey> = {
  accepted: 'calendar.guest.accepted',
  tentative: 'calendar.guest.tentative',
  declined: 'calendar.guest.declined',
  needs_action: 'calendar.guest.needs_action',
}

/** "Bob <bob@example.org>: Accepted", a guest chip's tooltip. */
export function useGuestTitle(): (guest: { address: string; name: string }, status: AttendeeStatus) => string {
  const t = useT()
  return (guest, status) =>
    t('calendar.guest.title', {
      person: guest.name.trim() === '' ? guest.address : `${guest.name} <${guest.address}>`,
      answer: t(ANSWER_LABELS[status]),
    })
}
