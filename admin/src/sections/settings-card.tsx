/** One setting's card on the Settings page. */
import { useState, type ReactNode } from 'react'
import type { SettingSource } from '@imapio/api/types'
import { Button } from '@imapio/ui/components/button'
import { Card, CardContent, CardHeader, CardTitle } from '@imapio/ui/components/card'
import { Notice } from '@imapio/ui/components/notice'
import { ConfirmDialog, StatusBadge } from '@/sections/admin-shared'
import { useT, type TranslationKey } from '@/i18n'

const SOURCE_TEXT: Record<SettingSource, TranslationKey> = {
  dashboard: 'admin.source.dashboard',
  file: 'admin.source.file',
  default: 'admin.source.default',
}

/**
 * One setting's card: its title and where the value comes from, the fields, any failure, then Save
 * and Reset. Reset is offered only where the value was set here, with the reason beside it otherwise.
 */
export function SettingCard({
  id,
  title,
  source,
  error,
  footer,
  onReset,
  children,
}: {
  id: string
  title: string
  source: SettingSource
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
    <Card aria-labelledby={`${id}-title`}>
      <CardHeader className="flex flex-row flex-wrap items-center gap-x-3 gap-y-1">
        <CardTitle>
          <h2 id={`${id}-title`}>{title}</h2>
        </CardTitle>
        <StatusBadge tone={fromDashboard ? 'good' : 'neutral'}>{t(SOURCE_TEXT[source])}</StatusBadge>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        {children}
        {error !== null && <Notice tone="danger">{error}</Notice>}
        <div className="flex flex-wrap items-center gap-2">
          {footer}
          <span className="flex items-center gap-2 sm:ms-auto">
            {!fromDashboard && (
              <span id={`${id}-reset-reason`} className="text-xs text-muted-foreground">
                {t('admin.notFromDashboard')}
              </span>
            )}
            <Button
              type="button"
              variant="ghost"
              disabled={!fromDashboard}
              aria-describedby={fromDashboard ? undefined : `${id}-reset-reason`}
              onClick={() => setResetOpen(true)}
            >
              {t('admin.settings.reset')}
            </Button>
          </span>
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
  )
}

