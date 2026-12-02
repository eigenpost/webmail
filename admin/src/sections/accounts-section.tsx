/** The admin app's Accounts page: who may sign in to this webmail and who may be added to it, in one card. */
import { useState } from 'react'
import { getSettings } from '@imapio/api'
import type { AccessSetting, Setting } from '@imapio/api/types'
import { Skeleton } from '@imapio/ui/components/skeleton'
import { AdminLoadError, Page, PageHeader } from '@/sections/admin-shared'
import { AccessCard } from '@/sections/access-card'
import { useAdminLoad } from '@/use-admin'
import { useT } from '@/i18n'

export function AccountsSection() {
  const t = useT()
  const { data, error, reload } = useAdminLoad(getSettings)
  // A save answers the setting as it now stands.
  const [saved, setSaved] = useState<Setting<AccessSetting> | null>(null)
  const access = saved ?? data?.access ?? null

  return (
    <Page width="form">
      <PageHeader title={t('admin.section.accounts')} />
      <p className="text-pretty">{t('admin.accounts.lead')}</p>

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
