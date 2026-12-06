/** A domain's catch-all: the mailbox taking mail for its unknown addresses, chosen from its mailboxes. */
import { useCallback, useState } from 'react'
import { listMailboxes, setCatchAll } from '@eigenpost/api'
import type { AdminDomain } from '@eigenpost/api/types'
import { Button } from '@eigenpost/ui/components/button'
import { Notice } from '@eigenpost/ui/components/notice'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { ConfirmDialog, SearchableSelect, SectionHeading } from '@/sections/admin-shared'
import { adminErrorText, useAdminLoad } from '@/use-admin'
import { useDomains } from '@/domains-state'
import { useOfflineReason } from '@/offline'
import { useT } from '@/i18n'

// Not an address (no local part), so it can't clash with a mailbox.
const NO_CATCH_ALL = '@'

/** The mailbox taking mail for the domain's unknown addresses; clearing it asks first. */
export function CatchAll({ domain }: { domain: AdminDomain }) {
  const t = useT()
  const notify = useNotify()
  const offlineReason = useOfflineReason()
  const { reload: reloadDomains } = useDomains()
  const name = domain.domain
  const load = useCallback(() => listMailboxes(name), [name])
  const { data, error, reload } = useAdminLoad(load)
  const [busy, setBusy] = useState(false)
  const [clearing, setClearing] = useState(false)

  const addresses = (data ?? []).map((mailbox) => mailbox.address)
  // The catch-all can sit on a mailbox in another domain; it still shows as chosen.
  if (domain.catchAll !== null && !addresses.includes(domain.catchAll)) addresses.unshift(domain.catchAll)
  const choices = [{ value: NO_CATCH_ALL, label: t('admin.domains.catchAllNone') }, ...addresses.map((address) => ({ value: address, label: address }))]

  async function apply(mailbox: string | null) {
    const startedAt = Date.now()
    setBusy(true)
    try {
      await setCatchAll(name, mailbox)
      reloadDomains()
    } catch (err) {
      notify({ tone: 'danger', text: adminErrorText(err, 'admin.domains.catchAllFailed'), startedAt })
    } finally {
      setBusy(false)
    }
  }

  return (
    <section className="flex flex-col gap-3" aria-labelledby="domain-catch-all">
      <SectionHeading id="domain-catch-all" title={t('admin.domains.catchAll')} />
      {error !== null ? (
        <Notice
          tone="danger"
          action={
            <Button type="button" variant="outline" size="sm" onClick={reload}>
              {t('admin.retry')}
            </Button>
          }
        >
          {adminErrorText(error, 'admin.mailboxes.loadFailed')}
        </Notice>
      ) : (
        <div className="max-w-md">
          <SearchableSelect
            id="domain-catch-all-select"
            choices={choices}
            value={domain.catchAll ?? NO_CATCH_ALL}
            disabled={data === null || busy || offlineReason !== undefined}
            searchLabel={t('admin.mailboxes.search')}
            noMatch={t('admin.noMatch')}
            onChange={(value) => {
              const mailbox = value === NO_CATCH_ALL ? null : value
              if (mailbox === domain.catchAll) return
              // Clearing it stops mail to unknown addresses arriving anywhere: asked first.
              if (mailbox === null) setClearing(true)
              else void apply(mailbox)
            }}
          />
        </div>
      )}
      <ConfirmDialog
        open={clearing}
        title={t('admin.domains.catchAllClearTitle', { domain: name })}
        body={t('admin.domains.catchAllClearWarning')}
        confirm={t('admin.domains.catchAllClear')}
        failed="admin.domains.catchAllFailed"
        onConfirm={async () => {
          await setCatchAll(name, null)
          reloadDomains()
        }}
        onClose={() => setClearing(false)}
      />
    </section>
  )
}

