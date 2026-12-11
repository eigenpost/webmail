/**
 * Whether a domain's mailboxes need a second factor. Required also keeps mail apps to app passwords, so
 * requiring it signs out every mail app still on the main password: a lockout, confirmed by typing the
 * domain. Making it optional again is asked once. Only the Eigenpost build of mox keeps factors.
 */
import { useCallback, useId, useState } from 'react'
import { ApiError, getDomainSecondFactor, setDomainSecondFactor } from '@eigenpost/api'
import { Button } from '@eigenpost/ui/components/button'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { AdminLoadError, ConfirmDialog, SectionHeading, StatusBadge, TypeToConfirmDialog } from '@/sections/admin-shared'
import { useAdminLoad } from '@/use-admin'
import { useOfflineReason } from '@/offline'
import { useT } from '@/i18n'

export function DomainSecondFactor({ domain }: { domain: string }) {
  const t = useT()
  const id = useId()
  const notify = useNotify()
  const offlineReason = useOfflineReason()
  const load = useCallback(() => getDomainSecondFactor(domain), [domain])
  const { data, error, reload } = useAdminLoad(load)
  const [asking, setAsking] = useState(false)
  const notSupported =
    (error instanceof ApiError && (error.code === 'not_supported' || error.code === 'not_found')) || data?.secondFactor === null
  const required = data?.secondFactor === 'required'
  const reason = notSupported ? t('admin.system.notSupported') : offlineReason

  async function change(to: boolean) {
    const startedAt = Date.now()
    await setDomainSecondFactor(domain, to)
    notify({ tone: 'success', text: to ? t('admin.secondFactor.requiredDone') : t('admin.secondFactor.optionalDone'), startedAt })
    reload()
  }

  return (
    <section className="flex flex-col gap-3" aria-labelledby={`${id}-title`}>
      <SectionHeading
        id={`${id}-title`}
        title={t('admin.secondFactor.title')}
        description={required ? t('admin.secondFactor.requiredMeaning') : undefined}
      >
        {data !== null && data.secondFactor !== null && (
          <StatusBadge tone={required ? 'good' : 'neutral'}>
            {required ? t('admin.secondFactor.required') : t('admin.secondFactor.optional')}
          </StatusBadge>
        )}
      </SectionHeading>
      {error !== null && !notSupported && <AdminLoadError error={error} fallback="admin.secondFactor.loadFailed" onRetry={reload} />}
      {data === null && error === null && <Skeleton className="h-9 w-56" />}
      {(data !== null || notSupported) && (
        <div className="flex flex-wrap gap-2">
          <UnavailableIf reason={reason}>
            <Button type="button" variant="outline" onClick={() => setAsking(true)}>
              {required ? t('admin.secondFactor.makeOptionalAction') : t('admin.secondFactor.requireAction')}
            </Button>
          </UnavailableIf>
        </div>
      )}
      <TypeToConfirmDialog
        open={asking && !required}
        title={t('admin.secondFactor.requireTitle', { domain })}
        body={t('admin.secondFactor.requireWarning')}
        expected={domain}
        typeLabel={t('admin.domains.typeDomain')}
        confirm={t('admin.secondFactor.require')}
        failed="admin.secondFactor.failed"
        onConfirm={() => change(true)}
        onClose={() => setAsking(false)}
      />
      <ConfirmDialog
        open={asking && required}
        title={t('admin.secondFactor.makeOptionalTitle', { domain })}
        body={t('admin.secondFactor.makeOptionalWarning')}
        confirm={t('admin.secondFactor.makeOptional')}
        failed="admin.secondFactor.failed"
        onConfirm={() => change(false)}
        onClose={() => setAsking(false)}
      />
    </section>
  )
}
