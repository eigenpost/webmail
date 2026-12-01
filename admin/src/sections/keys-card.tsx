/**
 * The keys that seal stored secrets (mailbox passwords, provider secrets, two-factor secrets), on the
 * Settings page. Rotate makes a new active key; stored secrets are resealed with it in the background,
 * and the card says so until it's done. The page doesn't poll: Refresh shows where it stands.
 */
import { useId, useState } from 'react'
import { listKeys, rotateKeys } from '@imapio/api'
import { Button } from '@imapio/ui/components/button'
import { Card, CardContent, CardHeader, CardTitle } from '@imapio/ui/components/card'
import { UnavailableIf } from '@imapio/ui/components/unavailable'
import { AdminListSkeleton, AdminLoadError, ConfirmDialog, StatusBadge, Time } from '@/sections/admin-shared'
import { RefreshButton } from '@/data-table'
import { useOfflineReason } from '@/offline'
import { useAdminLoad } from '@/use-admin'
import { useT } from '@/i18n'

export function KeysCard() {
  const t = useT()
  const id = useId()
  const offlineReason = useOfflineReason()
  const keys = useAdminLoad(listKeys)
  const [rotateOpen, setRotateOpen] = useState(false)
  const resealing = keys.data?.resealing === true

  return (
    <section aria-labelledby={`${id}-title`}>
    <Card>
      <CardHeader className="flex flex-row flex-wrap items-center gap-x-3 gap-y-1">
        <CardTitle>
          <h3 id={`${id}-title`}>{t('admin.keys.title')}</h3>
        </CardTitle>
        {resealing && <StatusBadge tone="warning">{t('admin.keys.resealing')}</StatusBadge>}
        <span className="ms-auto">
          <RefreshButton loadedAt={keys.loadedAt} loading={keys.loading} onRefresh={keys.reload} />
        </span>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        {keys.error !== null && <AdminLoadError error={keys.error} fallback="admin.keys.loadFailed" onRetry={keys.reload} />}
        {keys.data === null && keys.error === null && <AdminListSkeleton rows={2} />}
        {keys.data !== null && (
          <ul aria-label={t('admin.keys.title')} className="flex flex-col divide-y rounded-lg border">
            {keys.data.keys.map((key) => (
              <li key={key.id} className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2 text-sm">
                {/* A key is known by when it was made; its id is there for the logs. */}
                <span className="flex min-w-0 flex-1 flex-col">
                  <span className="text-sm">
                    {t('admin.keys.created')} <Time at={key.createdAt} />
                  </span>
                  <code dir="ltr" className="truncate font-mono text-xs text-muted-foreground" title={key.id}>
                    {key.id}
                  </code>
                </span>
                {key.active ? (
                  <StatusBadge tone="good">{t('admin.keys.active')}</StatusBadge>
                ) : (
                  <StatusBadge tone="neutral">{t('admin.keys.retired')}</StatusBadge>
                )}
              </li>
            ))}
          </ul>
        )}
        <div className="flex flex-wrap items-center gap-2">
          <UnavailableIf reason={offlineReason ?? (resealing ? t('admin.keys.resealing') : undefined)}>
            <Button type="button" variant="outline" disabled={keys.data === null} onClick={() => setRotateOpen(true)}>
              {t('admin.keys.rotate')}
            </Button>
          </UnavailableIf>
        </div>
      </CardContent>
      <ConfirmDialog
        open={rotateOpen}
        title={t('admin.keys.rotateTitle')}
        body={t('admin.keys.rotateBody')}
        confirm={t('admin.keys.rotate')}
        destructive={false}
        failed="admin.keys.rotateFailed"
        onConfirm={async () => {
          await rotateKeys()
          keys.reload()
        }}
        onClose={() => setRotateOpen(false)}
      />
    </Card>
    </section>
  )
}
