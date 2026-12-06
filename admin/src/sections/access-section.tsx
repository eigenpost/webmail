/** The admin app's Access page: the defaults for who may sign in to this webmail and what accounts they may add, in one card. */
import { useState } from 'react'
import { getSettings } from '@eigenpost/api'
import type { AccessSetting, Setting } from '@eigenpost/api/types'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { AdminLoadError, Page, PageHeader } from '@/sections/admin-shared'
import { AccessLead, AccessCard } from '@/sections/access-card'
import { useAdminLoad } from '@/use-admin'
import { useT } from '@/i18n'

export function AccessSection() {
  const t = useT()
  const { data, error, reload } = useAdminLoad(getSettings)
  // A save answers the setting as it now stands.
  const [saved, setSaved] = useState<Setting<AccessSetting> | null>(null)
  const access = saved ?? data?.access ?? null

  return (
    <Page width="form">
      <PageHeader title={t('admin.section.access')} lead={<AccessLead />} />

      {error !== null && <AdminLoadError error={error} fallback="admin.settings.loadFailed" onRetry={reload} />}

      {data === null && error === null && (
        <div role="status">
          <span className="sr-only">{t('admin.loading')}</span>
          <Skeleton className="h-96 w-full rounded-xl" />
        </div>
      )}

      {access !== null && <AccessCard setting={access} onSaved={setSaved} />}
    </Page>
  )
}
