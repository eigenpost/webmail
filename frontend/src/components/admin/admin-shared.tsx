/**
 * What the administration sections show alike: the domain picker, the heading, loading rows, and
 * a failed load, where `404 not_found` reads as there being no mail server to manage rather than
 * as a failure.
 */
import { useId } from 'react'
import { Button } from '@imapio/ui/components/button'
import { Label } from '@imapio/ui/components/label'
import { Notice } from '@imapio/ui/components/notice'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@imapio/ui/components/select'
import { Skeleton } from '@imapio/ui/components/skeleton'
import { adminErrorText, isNoServer } from '@/hooks/use-admin'
import type { AdminDomain } from '@imapio/api/types'
import { useT, type TranslationKey } from '@/i18n'

export function DomainPicker({ domains, value, onChange }: { domains: AdminDomain[]; value: string; onChange: (domain: string) => void }) {
  const t = useT()
  const id = useId()
  if (domains.length < 2) return null
  return (
    <div className="flex max-w-lg flex-col gap-1.5">
      <Label htmlFor={id}>{t('settings.admin.domain')}</Label>
      <Select
        value={value}
        onValueChange={(next) => {
          if (next) onChange(next)
        }}
        items={domains.map((item) => ({ value: item.domain, label: item.domain }))}
      >
        <SelectTrigger id={id} className="w-full">
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          {domains.map((item) => (
            <SelectItem key={item.domain} value={item.domain}>
              <span className="truncate">{item.domain}</span>
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    </div>
  )
}

/** A failed load: no mail server here, or the error with Retry. */
export function AdminLoadError({ error, fallback, onRetry }: { error: unknown; fallback: TranslationKey; onRetry: () => void }) {
  const t = useT()
  if (isNoServer(error)) {
    return (
      <Notice tone="neutral" className="max-w-2xl">
        {t('settings.admin.noServer')}
      </Notice>
    )
  }
  return (
    <Notice
      tone="danger"
      className="max-w-2xl"
      action={
        <Button type="button" variant="outline" size="sm" onClick={onRetry}>
          {t('settings.shared.retry')}
        </Button>
      }
    >
      {adminErrorText(error, fallback)}
    </Notice>
  )
}

export function AdminListSkeleton({ rows = 2 }: { rows?: number }) {
  const t = useT()
  return (
    <div className="flex max-w-2xl flex-col gap-1.5" role="status">
      <span className="sr-only">{t('settings.admin.loading')}</span>
      {Array.from({ length: rows }).map((_, i) => (
        <Skeleton key={i} className="h-12 w-full" />
      ))}
    </div>
  )
}

/** The section's heading, as every Settings section has it. */
export function AdminHeader({ title }: { title: TranslationKey }) {
  const t = useT()
  return (
    <header>
      <h2 className="text-lg font-semibold">{t(title)}</h2>
    </header>
  )
}
