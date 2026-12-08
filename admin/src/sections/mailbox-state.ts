/**
 * What a mailbox's quick look and page share besides their parts: how it stands, loaded once (the
 * mailbox, its recent sign-ins and its suppressed addresses, each loading and failing on its own), what
 * each action asks first, why a set-password link can't go, and turning it back on.
 */
import { useCallback, useState } from 'react'
import { getMailbox, listMailboxSignIns, listSuppressed, setMailboxDisabled } from '@eigenpost/api'
import type { AdminMailbox, AdminMailboxDetail, AdminSignIn, SuppressedAddress } from '@eigenpost/api/types'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { adminErrorText, useAdminLoad, type Loaded } from '@/use-admin'
import { useOfflineReason } from '@/offline'
import { useT } from '@/i18n'

/** What a mailbox action asks first, by kind. */
export type MailboxAction = { kind: 'reset' | 'turnOff' | 'delete'; mailbox: AdminMailbox } | { kind: 'turnOffMany'; addresses: string[] }

export interface MailboxFacts {
  /** The mailbox as last loaded, or as a save answered it since. */
  mailbox: AdminMailboxDetail | null
  detail: Loaded<AdminMailboxDetail>
  signIns: Loaded<AdminSignIn[]>
  suppressed: Loaded<SuppressedAddress[]>
  /** The mailbox as a change answered it, shown until the next load. */
  setSaved: (mailbox: AdminMailboxDetail) => void
}

export function useMailboxFacts(address: string): MailboxFacts {
  const loadDetail = useCallback(() => getMailbox(address), [address])
  const loadSignIns = useCallback(() => listMailboxSignIns(address), [address])
  const loadSuppressed = useCallback(() => listSuppressed(address), [address])
  const detail = useAdminLoad(loadDetail)
  const signIns = useAdminLoad(loadSignIns)
  const suppressed = useAdminLoad(loadSuppressed)
  // A saved answer holds only over the load it was made on: a newer load wins.
  const [saved, setSaved] = useState<{ over: Date | null; mailbox: AdminMailboxDetail } | null>(null)
  const mailbox = saved !== null && saved.over === detail.loadedAt ? saved.mailbox : detail.data
  return {
    mailbox,
    detail,
    signIns,
    suppressed,
    setSaved: (next) => setSaved({ over: detail.loadedAt, mailbox: next }),
  }
}

/** Why a set-password link can't go to this mailbox, or undefined when it can. */
export function useLinkReason(mailbox: AdminMailboxDetail | null, noSystemMail: boolean): string | undefined {
  const t = useT()
  const offlineReason = useOfflineReason()
  if (offlineReason !== undefined) return offlineReason
  if (mailbox === null) return undefined
  if (mailbox.system) return t('admin.mailboxes.linkSystem')
  // The mailbox says whether a link can go; the link's own `404 unsupported` still counts, should that change meanwhile.
  if (noSystemMail || !mailbox.setPasswordLinks) return t('admin.mailboxes.linkNoSystemMail')
  return undefined
}

/** Why its password can't be reset, or undefined when it can: a system mailbox has none. */
export function useResetReason(mailbox: { system: boolean } | null): string | undefined {
  const t = useT()
  const offlineReason = useOfflineReason()
  if (offlineReason !== undefined) return offlineReason
  return mailbox?.system === true ? t('admin.mailboxes.linkSystem') : undefined
}

/** Turns a mailbox back on at once: nothing to ask, since it stops nothing. */
export function useTurnOn(onChanged: () => void) {
  const notify = useNotify()
  return async (address: string) => {
    const startedAt = Date.now()
    try {
      await setMailboxDisabled(address, false)
      onChanged()
    } catch (err) {
      notify({ tone: 'danger', text: adminErrorText(err, 'admin.mailboxes.updateFailed'), startedAt })
    }
  }
}
