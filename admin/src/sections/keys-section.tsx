/**
 * The Keys page, under Settings: the keys that seal stored secrets (mailbox passwords, provider
 * secrets, two-factor secrets). Rotate makes a new active key; stored secrets are resealed with it in
 * the background, and the page says so until it's done, or that it stopped, in which case rotating
 * again finishes it. The page doesn't poll: Refresh shows where it stands.
 */
import { useState } from 'react'
import { listKeys, rotateKeys } from '@imapio/api'
import { Button } from '@imapio/ui/components/button'
import { Unavailable, UnavailableIf } from '@imapio/ui/components/unavailable'
import { AdminListSkeleton, AdminLoadError, ConfirmDialog, Page, PageHeader, PageLead, StatusBadge, Time } from '@/sections/admin-shared'
import { RefreshButton } from '@/data-table'
import { useOfflineReason } from '@/offline'
import { useAdminLoad } from '@/use-admin'
import { useT } from '@/i18n'
import { FRAME } from '@/frame'

type Key = Awaited<ReturnType<typeof listKeys>>['keys'][number]

/** The active key first, then newest to oldest: the server lists them oldest first. */
function byNewest(keys: Key[]): Key[] {
  return [...keys].sort((a, b) => Number(b.active) - Number(a.active) || Date.parse(b.createdAt) - Date.parse(a.createdAt))
}

export function KeysSection() {
  const t = useT()
  const offlineReason = useOfflineReason()
  const keys = useAdminLoad(listKeys)
  const [rotateOpen, setRotateOpen] = useState(false)
  const resealing = keys.data?.resealing === true
  // A new rotation clears a stopped pass, so the two never show together.
  const resealFailed = !resealing && keys.data?.resealFailed === true

  let rotateReason = offlineReason
  if (rotateReason === undefined && keys.data === null) rotateReason = t('admin.keys.notLoaded')
  if (rotateReason === undefined && resealing) rotateReason = t('admin.keys.rotateWhileResealing')

  return (
    <Page width="form">
      <PageHeader title={t('admin.keys.title')}>
        {/* Always there, so a screen reader hears the state change after a refresh; empty, it takes back its gap. */}
        <span role="status" className="flex items-center empty:-me-2">
          {resealing && <StatusBadge tone="warning">{t('admin.keys.resealing')}</StatusBadge>}
          {resealFailed && <StatusBadge tone="warning">{t('admin.keys.resealFailed')}</StatusBadge>}
        </span>
        <RefreshButton loadedAt={keys.loadedAt} loading={keys.loading} onRefresh={keys.reload} />
        <UnavailableIf reason={rotateReason}>
          <Button type="button" variant={resealFailed ? 'default' : 'outline'} onClick={() => setRotateOpen(true)}>
            {resealFailed ? t('admin.keys.rotateAgain') : t('admin.keys.rotate')}
          </Button>
        </UnavailableIf>
      </PageHeader>
      <PageLead>{t('admin.keys.lead')}</PageLead>
      {keys.error !== null && <AdminLoadError error={keys.error} fallback="admin.keys.loadFailed" onRetry={keys.reload} />}
      {keys.data === null && keys.error === null && <AdminListSkeleton rows={2} />}
      {keys.data !== null && (
        <ul aria-label={t('admin.keys.title')} className={`${FRAME} flex flex-col divide-y`}>
          {byNewest(keys.data.keys).map((key) => (
            <li key={key.id} className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2 text-sm">
              {/* A key is known by when it was added; its id is there for the logs and the command line. */}
              <span className="flex min-w-0 flex-1 flex-col">
                <span className="text-sm">
                  {t('admin.keys.added')} <Time at={key.createdAt} />
                </span>
                <code dir="ltr" className="truncate font-mono text-xs text-muted-foreground" title={key.id}>
                  <span className="sr-only">{t('admin.keys.id')} </span>
                  {key.id}
                </code>
              </span>
              {key.active ? (
                <StatusBadge tone="good">{t('admin.keys.active')}</StatusBadge>
              ) : (
                <>
                  <StatusBadge tone="neutral">{t('admin.keys.retired')}</StatusBadge>
                  <Unavailable reason={t('admin.keys.retireCommandLine')}>
                    <Button type="button" variant="outline" size="sm">
                      {t('admin.keys.retire')}
                    </Button>
                  </Unavailable>
                </>
              )}
            </li>
          ))}
        </ul>
      )}
      <ConfirmDialog
        open={rotateOpen}
        title={t('admin.keys.rotateTitle')}
        body={`${t('admin.keys.rotateBody')} ${t('admin.keys.rotateBackup')}`}
        confirm={t('admin.keys.rotate')}
        destructive={false}
        failed="admin.keys.rotateFailed"
        onConfirm={async () => {
          await rotateKeys()
          keys.reload()
        }}
        onClose={() => setRotateOpen(false)}
      />
    </Page>
  )
}
