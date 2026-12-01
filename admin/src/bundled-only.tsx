/**
 * A page that manages the mail server Imapio runs. Where Imapio doesn't run one, the page is its
 * title and one line saying so, rather than a failed load.
 */
import { CircleSlashIcon } from 'lucide-react'
import { AdminListSkeleton, Page, PageHeader } from '@/sections/admin-shared'
import { useBundled } from '@/app-info-state'
import type { Section } from '@/section-list'
import { useT } from '@/i18n'

export function BundledOnly({ section }: { section: Section }) {
  const t = useT()
  const bundled = useBundled()
  if (bundled === true) return <section.Component />
  return (
    <Page width="wide">
      <PageHeader title={t(section.label)} />
      {bundled === undefined ? (
        <AdminListSkeleton rows={3} />
      ) : (
        <p aria-disabled="true" className="flex items-center gap-2 text-sm text-muted-foreground">
          <CircleSlashIcon aria-hidden="true" className="size-4 shrink-0" />
          {t('admin.bundledOnly')}
        </p>
      )}
    </Page>
  )
}
