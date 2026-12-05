import type { AttendeeStatus } from '@imapio/api/types'
import { useT } from '@/i18n'

/** "Bob <bob@example.org>: Accepted", a guest chip's tooltip. */
export function useGuestTitle(): (guest: { address: string; name: string }, status: AttendeeStatus) => string {
  const t = useT()
  return (guest, status) =>
    t('calendar.guest.title', {
      person: guest.name.trim() === '' ? guest.address : `${guest.name} <${guest.address}>`,
      answer: t(`calendar.guest.${status}`),
    })
}
