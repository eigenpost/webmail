/**
 * A mailbox's second factors as the mail server keeps them, names only, and the reset for someone who
 * lost them all: every factor and recovery code goes, the mailbox is signed out everywhere and its app
 * passwords removed. Hard to undo by a slip, so the address is typed. Only the Eigenpost build of mox
 * keeps factors; on another server the section stays, saying so.
 */
import { useCallback, useId, useState } from 'react'
import { ApiError, listMailboxFactors, resetMailboxFactors } from '@eigenpost/api'
import type { FactorType } from '@eigenpost/api/types'
import { Button } from '@eigenpost/ui/components/button'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { FingerprintIcon, SmartphoneIcon } from 'lucide-react'
import { AdminListSkeleton, AdminLoadError, EmptyLine, SectionHeading, StatusBadge, TypeToConfirmDialog } from '@/sections/admin-shared'
import { EntryList, type ListEntry } from '@/sections/access-rows'
import { useAdminLoad } from '@/use-admin'
import { useOfflineReason } from '@/offline'
import { formatCount, formatDay } from '@/format'
import { useT, type TranslationKey } from '@/i18n'

const TYPE_LABEL: Record<FactorType, TranslationKey> = {
  totp: 'admin.factors.type.totp',
  passkey: 'admin.factors.type.passkey',
  email: 'admin.factors.type.email',
}

export function MailboxFactors({ address, onReset }: { address: string; onReset: () => void }) {
  const t = useT()
  const id = useId()
  const notify = useNotify()
  const offlineReason = useOfflineReason()
  const load = useCallback(() => listMailboxFactors(address), [address])
  const { data, error, reload } = useAdminLoad(load)
  const [asking, setAsking] = useState(false)
  const notSupported = error instanceof ApiError && error.code === 'not_supported'
  const title = t('admin.factors.title')
  const resetReason = notSupported
    ? t('admin.system.notSupported')
    : data !== null && data.length === 0
      ? t('admin.factors.noneToReset')
      : data === null
        ? t('admin.loading')
        : offlineReason

  const entries = (data ?? []).map(
    (factor): ListEntry => ({
      key: factor.id,
      label: factor.name,
      name: factor.name,
      detail: (
        <>
          {t('admin.factors.added', { date: formatDay(factor.createdAt) })}
          {' · '}
          {factor.lastUsedAt === null ? t('admin.factors.neverUsed') : t('admin.factors.lastUsed', { date: formatDay(factor.lastUsedAt) })}
        </>
      ),
      icon: factor.type === 'passkey' ? FingerprintIcon : SmartphoneIcon,
      // Only the person removes a factor, in the webmail; the reset below takes them all.
      fixed: <StatusBadge tone="neutral">{t(TYPE_LABEL[factor.type])}</StatusBadge>,
    }),
  )

  return (
    <section className="flex max-w-3xl flex-col gap-3" aria-labelledby={`${id}-title`}>
      <SectionHeading
        id={`${id}-title`}
        title={title}
        count={data === null || data.length === 0 ? undefined : formatCount(data.length)}
      />
      {notSupported && <EmptyLine>{t('admin.system.notSupported')}</EmptyLine>}
      {error !== null && !notSupported && <AdminLoadError error={error} fallback="admin.factors.loadFailed" onRetry={reload} />}
      {data === null && error === null && <AdminListSkeleton rows={2} />}
      {data !== null && data.length === 0 && <EmptyLine>{t('admin.factors.none')}</EmptyLine>}
      {data !== null && data.length > 0 && (
        <EntryList title={title} labelledBy={`${id}-title`} entries={entries} disabled onRemove={() => undefined} />
      )}
      <div className="flex flex-wrap gap-2">
        <UnavailableIf reason={resetReason}>
          <Button type="button" variant="outline" onClick={() => setAsking(true)}>
            {t('admin.factors.resetAction')}
          </Button>
        </UnavailableIf>
      </div>
      <TypeToConfirmDialog
        open={asking}
        title={t('admin.factors.resetTitle', { address })}
        body={t('admin.factors.resetWarning')}
        expected={address}
        typeLabel={t('admin.mailboxes.typeAddress')}
        confirm={t('admin.factors.reset')}
        failed="admin.factors.resetFailed"
        onConfirm={async (typed) => {
          const startedAt = Date.now()
          await resetMailboxFactors(address, typed)
          notify({ tone: 'success', text: t('admin.factors.resetDone', { address }), startedAt })
          reload()
          onReset()
        }}
        onClose={() => setAsking(false)}
      />
    </section>
  )
}
