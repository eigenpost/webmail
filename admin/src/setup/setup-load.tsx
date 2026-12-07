/** What the steps after the first administrator share: the settings as loaded, and its loading and failed states. */
import { Button } from '@eigenpost/ui/components/button'
import { Notice } from '@eigenpost/ui/components/notice'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { setupErrorText } from '@/setup/setup-errors'
import { useT } from '@/i18n'

export function StepSkeleton() {
  const t = useT()
  return (
    <div className="flex flex-col gap-3" role="status">
      <span className="sr-only">{t('admin.loading')}</span>
      <Skeleton className="h-4 w-1/3" />
      <Skeleton className="h-8 w-full" />
      <Skeleton className="ms-auto h-8 w-24" />
    </div>
  )
}

export function StepLoadError({ error, onRetry }: { error: unknown; onRetry: () => void }) {
  const t = useT()
  return (
    <Notice
      tone="danger"
      action={
        <Button type="button" variant="outline" size="sm" onClick={onRetry}>
          {t('admin.retry')}
        </Button>
      }
    >
      {setupErrorText(error, 'admin.settings.loadFailed')}
    </Notice>
  )
}
