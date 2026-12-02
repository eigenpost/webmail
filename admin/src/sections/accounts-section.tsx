/**
 * The admin app's Accounts page: who may sign in, which accounts people may add, then the mail services
 * outside this install whose accounts may be used here. A list's save asks again what the lists leave of
 * each outside service, so a ruled-out service shows at once.
 */
import { useState } from 'react'
import { getExternalAccountsEffect, getSettings } from '@imapio/api'
import type { OperatorSettingKey, OperatorSettings } from '@imapio/api/types'
import { Skeleton } from '@imapio/ui/components/skeleton'
import { AdminLoadError, Page, PageHeader } from '@/sections/admin-shared'
import { AccessCard } from '@/sections/access-cards'
import { OutsideAccounts } from '@/sections/outside-accounts'
import { useAdminLoad } from '@/use-admin'
import { useT } from '@/i18n'

export function AccountsSection() {
  const t = useT()
  const { data, error, reload } = useAdminLoad(getSettings)
  // What the lists leave of each outside service. An older server without the route, or a failed load, adds nothing.
  const effect = useAdminLoad(getExternalAccountsEffect)
  // Each part's saves land here, so one saving never resets what another has unsaved.
  const [saved, setSaved] = useState<Partial<OperatorSettings>>({})
  const settings = data === null ? null : { ...data, ...saved }

  function update<K extends OperatorSettingKey>(key: K, setting: OperatorSettings[K]) {
    setSaved((previous) => ({ ...previous, [key]: setting }))
  }

  return (
    <Page width="form">
      <PageHeader title={t('admin.section.accounts')} />

      {error !== null && <AdminLoadError error={error} fallback="admin.settings.loadFailed" onRetry={reload} />}

      {settings === null && error === null && (
        <div className="flex flex-col gap-4" role="status">
          <span className="sr-only">{t('admin.loading')}</span>
          {Array.from({ length: 2 }).map((_, i) => (
            <Skeleton key={i} className="h-40 w-full rounded-xl" />
          ))}
        </div>
      )}

      {settings !== null && (
        <>
          <div className="flex flex-col gap-6">
            <AccessCard
              key={`signIn-${JSON.stringify(settings.signIn)}`}
              settingKey="signIn"
              title="admin.settings.signIn.title"
              setting={settings.signIn}
              onSaved={(next) => {
                update('signIn', next)
                effect.reload()
              }}
            />
            <AccessCard
              key={`addAccount-${JSON.stringify(settings.addAccount)}`}
              settingKey="addAccount"
              title="admin.settings.addAccount.title"
              setting={settings.addAccount}
              onSaved={(next) => {
                update('addAccount', next)
                effect.reload()
              }}
            />
          </div>
          <OutsideAccounts setting={settings.externalAccounts} effect={effect.data} onSaved={(next) => update('externalAccounts', next)} />
        </>
      )}
    </Page>
  )
}
