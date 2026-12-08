/**
 * A mailbox's quick look, in a panel at the side (the whole screen on a phone), opened from the Mailboxes
 * page's row menu and kept in the address (`?mailbox=`): its address and state, how it stands (storage,
 * sign-ins, suppressed addresses, send limits), the two password actions, and the way to its page, where
 * everything else is.
 */
import { useState } from 'react'
import { Link } from 'react-router'
import type { AdminMailbox } from '@eigenpost/api/types'
import { Button, buttonVariants } from '@eigenpost/ui/components/button'
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from '@eigenpost/ui/components/sheet'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { cn } from '@eigenpost/ui/lib/utils'
import { AdminLoadError } from '@/sections/admin-shared'
import { MailboxBadges, SetPasswordLinkDialog } from '@/sections/mailbox-actions'
import { useLinkReason, useMailboxFacts, type MailboxAction } from '@/sections/mailbox-state'
import { MailboxStatusBand } from '@/sections/mailbox-status'
import { mailboxPath } from '@/domains-state'
import { useOfflineReason } from '@/offline'
import { useT } from '@/i18n'

export function MailboxQuickLook({
  address,
  round,
  onClose,
  onAct,
}: {
  address: string | null
  /** Changes after anything changed the mailbox, so the panel loads it again. */
  round: number
  onClose: () => void
  onAct: (action: MailboxAction) => void
}) {
  // The address stays while the panel animates closed.
  const [kept, setKept] = useState(address)
  if (address !== null && address !== kept) setKept(address)

  return (
    <Sheet
      open={address !== null}
      onOpenChange={(open) => {
        if (!open) onClose()
      }}
    >
      <SheetContent side="end" className="gap-0 overflow-y-auto data-[side=end]:w-full data-[side=end]:sm:max-w-lg">
        {kept !== null && <QuickLook key={`${kept}-${round}`} address={kept} onAct={onAct} />}
      </SheetContent>
    </Sheet>
  )
}

function QuickLook({ address, onAct }: { address: string; onAct: (action: MailboxAction) => void }) {
  const t = useT()
  const offlineReason = useOfflineReason()
  const facts = useMailboxFacts(address)
  const { mailbox, detail } = facts
  const [sendingLink, setSendingLink] = useState(false)
  const [noSystemMail, setNoSystemMail] = useState(false)
  const linkReason = useLinkReason(mailbox, noSystemMail)
  const summary: AdminMailbox | null =
    mailbox === null ? null : { address: mailbox.address, addresses: mailbox.addresses, disabled: mailbox.disabled, system: mailbox.system }

  return (
    <>
      <SheetHeader className="gap-2 pe-12">
        <SheetTitle className="break-all">{address}</SheetTitle>
        <SheetDescription className={cn(!mailbox?.name && 'sr-only')}>{mailbox?.name || t('admin.mailboxes.detail')}</SheetDescription>
        {summary !== null && (
          <span className="flex flex-wrap items-center gap-1.5 pt-1">
            <MailboxBadges mailbox={summary} />
          </span>
        )}
      </SheetHeader>
      <div className="flex flex-col gap-4 px-4 pb-4">
        {detail.error !== null && <AdminLoadError error={detail.error} fallback="admin.mailboxes.detailFailed" onRetry={detail.reload} />}
        <MailboxStatusBand address={address} facts={facts} />
        <div className="flex flex-wrap gap-2">
          <Link to={mailboxPath(address)} className={buttonVariants()}>
            {t('admin.mailboxes.openMailbox')}
          </Link>
          <UnavailableIf reason={offlineReason}>
            <Button type="button" variant="outline" disabled={summary === null} onClick={() => summary !== null && onAct({ kind: 'reset', mailbox: summary })}>
              {t('admin.mailboxes.resetPassword')}
            </Button>
          </UnavailableIf>
          <UnavailableIf reason={linkReason}>
            <Button type="button" variant="outline" disabled={mailbox === null} onClick={() => setSendingLink(true)}>
              {t('admin.mailboxes.sendLink')}
            </Button>
          </UnavailableIf>
        </div>
      </div>
      <SetPasswordLinkDialog open={sendingLink} address={address} onUnsupported={() => setNoSystemMail(true)} onClose={() => setSendingLink(false)} />
    </>
  )
}
