/** One setting's card on a Settings page. */
import { useEffect, useEffectEvent, useRef, useState, type ReactNode } from 'react'
import type { SettingSource } from '@imapio/api/types'
import { Button } from '@imapio/ui/components/button'
import { Card, CardContent, CardHeader, CardTitle } from '@imapio/ui/components/card'
import { DropdownMenuItem } from '@imapio/ui/components/dropdown-menu'
import { Notice } from '@imapio/ui/components/notice'
import { UnavailableIf } from '@imapio/ui/components/unavailable'
import { ConfirmDialog, StatusBadge } from '@/sections/admin-shared'
import { RowMenu, UnavailableItem } from '@/data-table'
import { useOfflineReason } from '@/offline'
import { useT, type TranslationKey } from '@/i18n'

const SOURCE_TEXT: Record<SettingSource, TranslationKey> = {
  dashboard: 'admin.source.dashboard',
  file: 'admin.source.file',
  default: 'admin.source.default',
}

const ALREADY_TEXT: Record<Exclude<SettingSource, 'dashboard'>, TranslationKey> = {
  file: 'admin.settings.alreadyFile',
  default: 'admin.settings.alreadyDefault',
}

/**
 * One setting's card: its title, where the value comes from and, while nothing is set, what that
 * costs; the fields, any failure, then Save and the card's own actions. Reset sits in the header's
 * menu and works only where the value was set here; elsewhere it stays there, disabled, saying the
 * value is already the file's or the default. A failed save moves focus to the field it names, or to
 * the failure.
 */
export function SettingCard({
  id,
  anchor,
  title,
  source,
  fileSet,
  unset = false,
  effect,
  warnUnset = false,
  error,
  errorField = null,
  fieldId,
  footer,
  onReset,
  reset,
  children,
}: {
  id: string
  /** The card's address on the page (`#webmail`). */
  anchor?: string
  title: string
  source: SettingSource
  /** The server file sets this key: Reset goes back to the file's value, not the default. */
  fileSet: boolean
  /** Nothing is set at all: the badge says so rather than naming a default. */
  unset?: boolean
  /** What going without the setting costs, shown only while it is unset. */
  effect?: string
  /** "Not set" in the warning tone: something stops working without it. */
  warnUnset?: boolean
  error: string | null
  /** The field a refused save names (`smtp.host`). */
  errorField?: string | null
  /** The id of the input for a named field, to move focus there. */
  fieldId?: (field: string) => string | undefined
  /** Save and anything else the card acts with. */
  footer?: ReactNode
  onReset: () => Promise<void>
  /** The confirmation's words, where Reset takes more than the one value away. */
  reset?: { title: string; confirm: string; destructive: boolean }
  children: ReactNode
}) {
  const t = useT()
  const [resetOpen, setResetOpen] = useState(false)
  const errorRef = useRef<HTMLDivElement>(null)
  const fromDashboard = source === 'dashboard'
  const showUnset = unset && !fromDashboard
  const showEffect = unset && effect !== undefined
  // Reset drops the dashboard's value, so the item names what takes over.
  const resetText: TranslationKey = fileSet ? 'admin.settings.resetToFile' : 'admin.settings.resetToDefault'
  const describedBy = [`${id}-source`, showEffect ? `${id}-effect` : null].filter((part) => part !== null).join(' ')

  const focusFailure = useEffectEvent((field: string | null) => {
    const named = field === null ? undefined : fieldId?.(field)
    const input = named === undefined ? null : document.getElementById(named)
    // A field not on screen as an input (a saved password) leaves the failure itself to focus.
    const target = input?.matches('input, textarea, button') ? input : errorRef.current
    target?.focus()
  })
  // Once per failure: a save clears the error before it tries again.
  useEffect(() => {
    if (error !== null) focusFailure(errorField)
  }, [error, errorField])

  return (
    <section id={anchor} aria-labelledby={`${id}-title`} className="scroll-mt-6">
      <Card>
        <CardHeader className="flex flex-row items-start gap-3">
          <div className="flex min-w-0 flex-1 flex-col gap-1">
            <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
              <CardTitle className="min-w-0 text-lg font-semibold tracking-tight">
                <h2 id={`${id}-title`} aria-describedby={describedBy} className="break-words">
                  {title}
                </h2>
              </CardTitle>
              <StatusBadge id={`${id}-source`} tone={showUnset && warnUnset ? 'warning' : 'neutral'}>
                {showUnset ? t('admin.source.none') : t(SOURCE_TEXT[source])}
              </StatusBadge>
            </div>
            {showEffect && (
              <p id={`${id}-effect`} className="text-sm text-muted-foreground">
                {effect}
              </p>
            )}
          </div>
          <RowMenu label={t('admin.actionsFor', { name: title })}>
            {fromDashboard ? (
              <DropdownMenuItem variant={reset?.destructive ? 'destructive' : 'default'} onClick={() => setResetOpen(true)}>
                {t(resetText)}
              </DropdownMenuItem>
            ) : (
              <UnavailableItem reason={t(ALREADY_TEXT[source])}>{t(resetText)}</UnavailableItem>
            )}
          </RowMenu>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          {children}
          {error !== null && (
            <Notice ref={errorRef} tabIndex={-1} tone="danger" className="outline-none">
              {error}
            </Notice>
          )}
          {footer !== undefined && <div className="flex flex-wrap items-center gap-2">{footer}</div>}
        </CardContent>
        <ConfirmDialog
          open={resetOpen}
          title={reset?.title ?? t(fileSet ? 'admin.settings.resetToFileTitle' : 'admin.settings.resetToDefaultTitle', { setting: title })}
          confirm={reset?.confirm ?? t(resetText)}
          destructive={reset?.destructive ?? false}
          failed="admin.settings.resetFailed"
          onConfirm={onReset}
          onClose={() => setResetOpen(false)}
        />
      </Card>
    </section>
  )
}

/** Set here: the server file's value taken over as it is, so it can be changed here from then on. */
export function TakeOverButton({ busy, onClick }: { busy: boolean; onClick: () => void }) {
  const t = useT()
  const offlineReason = useOfflineReason()
  return (
    <UnavailableIf reason={offlineReason}>
      <Button type="button" variant="outline" disabled={busy} onClick={onClick}>
        {busy ? t('admin.saving') : t('admin.settings.takeOver')}
      </Button>
    </UnavailableIf>
  )
}
