/**
 * A mailbox's app passwords, the ones its owner made for phones and mail apps, each with Remove. An
 * administrator never makes one: only the person does, in the webmail. Only the Eigenpost build of mox
 * knows them; on another server the section stays, saying so.
 */
import { useCallback, useId, useState } from 'react'
import { ApiError, listMailboxAppPasswords, removeMailboxAppPassword } from '@eigenpost/api'
import type { AppPasswordScope } from '@eigenpost/api/types'
import { KeyRoundIcon } from 'lucide-react'
import { AdminListSkeleton, AdminLoadError, ConfirmDialog, EmptyLine, SectionHeading } from '@/sections/admin-shared'
import { EntryList, type ListEntry } from '@/sections/access-rows'
import { useAdminLoad } from '@/use-admin'
import { useOfflineReason } from '@/offline'
import { formatCount, formatDay } from '@/format'
import { useT, type TranslationKey } from '@/i18n'

const SCOPE_LABEL: Record<AppPasswordScope, TranslationKey> = {
  mail: 'admin.appPasswords.scope.mail',
  calendar: 'admin.appPasswords.scope.calendar',
  both: 'admin.appPasswords.scope.both',
}

export function MailboxAppPasswords({ address }: { address: string }) {
  const t = useT()
  const id = useId()
  const offlineReason = useOfflineReason()
  const load = useCallback(() => listMailboxAppPasswords(address), [address])
  const { data, error, reload } = useAdminLoad(load)
  const [removing, setRemoving] = useState<string | null>(null)
  const notSupported = error instanceof ApiError && error.code === 'not_supported'
  const removingName = data?.find((item) => item.id === removing)?.name ?? ''
  const title = t('admin.appPasswords.title')

  const entries = (data ?? []).map(
    (item): ListEntry => ({
      key: item.id,
      label: item.name,
      name: item.name,
      detail: (
        <>
          {t(SCOPE_LABEL[item.scope])}
          {' · '}
          {t('admin.appPasswords.created', { date: formatDay(item.createdAt) })}
          {' · '}
          {item.lastUsedAt === null
            ? t('admin.appPasswords.neverUsed')
            : item.lastAddress
              ? t('admin.appPasswords.lastUsedFrom', { date: formatDay(item.lastUsedAt), address: item.lastAddress })
              : t('admin.appPasswords.lastUsed', { date: formatDay(item.lastUsedAt) })}
        </>
      ),
      icon: KeyRoundIcon,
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
      {error !== null && !notSupported && <AdminLoadError error={error} fallback="admin.appPasswords.loadFailed" onRetry={reload} />}
      {data === null && error === null && <AdminListSkeleton rows={2} />}
      {data !== null && data.length === 0 && <EmptyLine>{t('admin.appPasswords.none')}</EmptyLine>}
      {data !== null && data.length > 0 && (
        <EntryList
          title={title}
          labelledBy={`${id}-title`}
          entries={entries}
          disabled={offlineReason !== undefined}
          describedBy={offlineReason !== undefined ? `${id}-unavailable` : undefined}
          onRemove={setRemoving}
        />
      )}
      {data !== null && data.length > 0 && offlineReason !== undefined && (
        <p id={`${id}-unavailable`} className="text-[0.8rem] text-muted-foreground">
          {offlineReason}
        </p>
      )}
      <ConfirmDialog
        open={removing !== null}
        title={t('admin.appPasswords.removeTitle', { name: removingName })}
        body={t('admin.appPasswords.removeWarning')}
        confirm={t('admin.remove')}
        failed="admin.appPasswords.removeFailed"
        onConfirm={async () => {
          if (removing === null) return
          await removeMailboxAppPassword(address, removing)
          reload()
        }}
        onClose={() => setRemoving(null)}
      />
    </section>
  )
}
