/** One setting's card on a Settings page. */
import { useState, type ReactNode } from 'react'
import type { SettingSource } from '@imapio/api/types'
import { Button } from '@imapio/ui/components/button'
import { Card, CardContent, CardHeader, CardTitle } from '@imapio/ui/components/card'
import { Notice } from '@imapio/ui/components/notice'
import { UnavailableIf } from '@imapio/ui/components/unavailable'
import { ConfirmDialog, StatusBadge } from '@/sections/admin-shared'
import { useT, type TranslationKey } from '@/i18n'

const SOURCE_TEXT: Record<SettingSource, TranslationKey> = {
  dashboard: 'admin.source.dashboard',
  file: 'admin.source.file',
  default: 'admin.source.default',
}

/**
 * One setting's card: its title and where the value comes from, the fields, any failure, then Save
 * and Reset. Reset works only where the value was set here; elsewhere it stays in reach, disabled,
 * with the reason on hover and focus.
 */
export function SettingCard({
  id,
  title,
  source,
  unset = false,
  error,
  footer,
  onReset,
  children,
}: {
  id: string
  title: string
  source: SettingSource
  /** Nothing is set at all: the badge says so rather than naming a default. */
  unset?: boolean
  error: string | null
  /** Save and anything else the card acts with, before Reset. */
  footer?: ReactNode
  onReset: () => Promise<void>
  children: ReactNode
}) {
  const t = useT()
  const [resetOpen, setResetOpen] = useState(false)
  const fromDashboard = source === 'dashboard'
  return (
    <section aria-labelledby={`${id}-title`}>
      <Card>
        <CardHeader className="flex flex-row flex-wrap items-center gap-x-3 gap-y-1">
          <CardTitle className="text-lg font-semibold tracking-tight">
            <h2 id={`${id}-title`}>{title}</h2>
          </CardTitle>
          <StatusBadge tone="neutral">{unset && !fromDashboard ? t('admin.source.none') : t(SOURCE_TEXT[source])}</StatusBadge>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          {children}
          {error !== null && <Notice tone="danger">{error}</Notice>}
          <div className="flex flex-wrap items-center gap-2">
            {footer}
            <UnavailableIf reason={fromDashboard ? undefined : t('admin.notFromDashboard')}>
              <Button type="button" variant="ghost" className="ms-auto" onClick={() => setResetOpen(true)}>
                {t('admin.settings.reset')}
              </Button>
            </UnavailableIf>
          </div>
        </CardContent>
        <ConfirmDialog
          open={resetOpen}
          title={t('admin.settings.resetTitle', { setting: title })}
          confirm={t('admin.settings.reset')}
          destructive={false}
          failed="admin.settings.resetFailed"
          onConfirm={onReset}
          onClose={() => setResetOpen(false)}
        />
      </Card>
    </section>
  )
}
