/** One setting's card, and its Save. */
import { useEffect, useEffectEvent, useRef, useState, type ReactNode } from 'react'
import { ChevronRightIcon } from 'lucide-react'
import { Button } from '@imapio/ui/components/button'
import { Card, CardContent, CardHeader, CardTitle } from '@imapio/ui/components/card'
import { Notice } from '@imapio/ui/components/notice'
import { UnavailableIf } from '@imapio/ui/components/unavailable'
import { StatusBadge } from '@/sections/admin-shared'
import { useOfflineReason } from '@/offline'
import { useT } from '@/i18n'

/**
 * One setting's card: its title and, while nothing is set, what that costs; the fields, prefilled with
 * the value in force, any failure, then Save and the card's own actions. A failed save moves focus to the
 * field it names, or to the failure. A card that is rarely needed can be folded: its title then opens and
 * closes it, and a short summary stands beside it.
 */
export function SettingCard({
  id,
  anchor,
  title,
  unset = false,
  effect,
  warnUnset = false,
  error,
  errorField = null,
  fieldId,
  footer,
  fold,
  bare = false,
  children,
}: {
  id: string
  /** The card's address on the page (`#webmail`). */
  anchor?: string
  title: string
  /** Nothing is set at all: a badge says so. */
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
  /** Folded until opened: what the card holds, said beside the title, and whether it starts open. */
  fold?: { summary: string; defaultOpen: boolean }
  /** The page's only content: no frame and no title of its own, the page's heading naming it. */
  bare?: boolean
  children: ReactNode
}) {
  const t = useT()
  const [open, setOpen] = useState(fold?.defaultOpen ?? true)
  const shown = fold === undefined || open
  const errorRef = useRef<HTMLDivElement>(null)
  const showEffect = unset && effect !== undefined
  const describedBy = [unset ? `${id}-unset` : null, showEffect ? `${id}-effect` : null].filter((part) => part !== null).join(' ')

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

  const failure = error !== null && (
    <Notice ref={errorRef} tabIndex={-1} tone="danger" className="outline-none">
      {error}
    </Notice>
  )
  if (bare) {
    return (
      <section id={anchor} aria-label={title} className="flex scroll-mt-6 flex-col gap-6">
        {children}
        {failure}
        {/* The page is the setting, often longer than the screen: Save stays in reach at its foot, pinned past the page padding so nothing shows under it. */}
        {footer !== undefined && <div className="sticky -bottom-4 z-10 flex flex-wrap items-center gap-2 border-t sm:-bottom-6 bg-background py-3">{footer}</div>}
      </section>
    )
  }

  return (
    <section id={anchor} aria-labelledby={`${id}-title`} className="scroll-mt-6">
      <Card>
        <CardHeader className="flex flex-row items-start gap-3">
          <div className="flex min-w-0 flex-1 flex-col gap-1">
            <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
              <CardTitle className="min-w-0 text-lg font-semibold tracking-tight">
                <h2 id={`${id}-title`} aria-describedby={describedBy === '' ? undefined : describedBy} className="break-words">
                  {fold === undefined ? (
                    title
                  ) : (
                    <button
                      type="button"
                      aria-expanded={open}
                      aria-controls={`${id}-content`}
                      className="-ms-1 inline-flex min-h-8 items-center gap-1 rounded-md px-1 text-start outline-none focus-visible:ring-2 focus-visible:ring-ring pointer-coarse:min-h-11 [&[aria-expanded=true]>svg]:rotate-90 rtl:[&[aria-expanded=true]>svg]:-rotate-90"
                      onClick={() => setOpen((value) => !value)}
                    >
                      <ChevronRightIcon aria-hidden className="size-4 shrink-0 transition-transform duration-(--motion-fast) ease-motion rtl:-scale-x-100" />
                      {title}
                    </button>
                  )}
                </h2>
              </CardTitle>
              {unset && (
                <StatusBadge id={`${id}-unset`} tone={warnUnset ? 'warning' : 'neutral'}>
                  {t('admin.source.none')}
                </StatusBadge>
              )}
              {fold !== undefined && <span className="text-sm text-muted-foreground tabular-nums">{fold.summary}</span>}
            </div>
            {showEffect && (
              <p id={`${id}-effect`} className="text-sm text-muted-foreground">
                {effect}
              </p>
            )}
          </div>
        </CardHeader>
        <CardContent id={`${id}-content`} hidden={!shown} className="flex flex-col gap-4">
          {children}
          {failure}
          {/* The page is the setting, often longer than the screen: Save stays in reach at its foot, on the card's colour. */}
          {footer !== undefined && <div className="sticky -bottom-4 z-10 flex flex-wrap items-center gap-2 border-t sm:-bottom-6 bg-card py-3">{footer}</div>}
        </CardContent>
      </Card>
    </section>
  )
}

/** Save, unavailable while offline, until something changed, or for `reason`, each said. */
export function SaveButton({ busy, dirty, reason }: { busy: boolean; dirty: boolean; reason?: string }) {
  const t = useT()
  const offlineReason = useOfflineReason()
  // With changes made, why they can't be saved yet is said beside Save, not only on hover.
  const held = offlineReason ?? (dirty ? reason : undefined)
  return (
    <>
      <UnavailableIf reason={held ?? (dirty ? undefined : t('admin.settings.noChanges'))}>
        <Button type="submit" disabled={busy}>
          {busy ? t('admin.saving') : t('admin.save')}
        </Button>
      </UnavailableIf>
      {held !== undefined && (
        <span aria-hidden className="text-sm text-muted-foreground">
          {held}
        </span>
      )}
    </>
  )
}
