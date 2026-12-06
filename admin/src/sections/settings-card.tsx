/** One setting, and its Save: a heading and what it holds, or a whole page's question with no heading of its own. */
import { useEffect, useEffectEvent, useRef, useState, type ReactNode } from 'react'
import { ChevronRightIcon } from 'lucide-react'
import { Button } from '@eigenpost/ui/components/button'
import { Notice } from '@eigenpost/ui/components/notice'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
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
  description,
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
  /** What the setting is for, in one line under its heading. */
  description?: string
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
        {description !== undefined && <p className="max-w-prose text-sm text-muted-foreground">{description}</p>}
        {children}
        {failure}
        {/* The page is the setting, often longer than the screen: Save stays in reach at its foot, pinned past the page padding so nothing shows under it. */}
        {footer !== undefined && <SaveBar>{footer}</SaveBar>}
      </section>
    )
  }

  // Laid out as the Access page lays out a question: a plain heading, what it holds, then its Save. No box.
  return (
    <section id={anchor} aria-labelledby={`${id}-title`} className="flex scroll-mt-6 flex-col gap-4">
      <div className="flex flex-col gap-1">
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
          <h2 id={`${id}-title`} aria-describedby={describedBy === '' ? undefined : describedBy} className="min-w-0 text-base font-semibold break-words">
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
          {unset && (
            <StatusBadge id={`${id}-unset`} tone={warnUnset ? 'warning' : 'neutral'}>
              {t('admin.source.none')}
            </StatusBadge>
          )}
          {fold !== undefined && <span className="text-sm text-muted-foreground tabular-nums">{fold.summary}</span>}
        </div>
        {description !== undefined && <p className="max-w-prose text-sm text-muted-foreground">{description}</p>}
        {showEffect && (
          <p id={`${id}-effect`} className="max-w-prose text-sm text-muted-foreground">
            {effect}
          </p>
        )}
      </div>
      <div id={`${id}-content`} hidden={!shown} className="flex flex-col gap-4">
        {children}
        {failure}
        {/* Save stays in reach at the setting's foot, pinned past the page padding as on every settings page. */}
        {footer !== undefined && <SaveBar>{footer}</SaveBar>}
      </div>
    </section>
  )
}

/**
 * A form's Save and its own actions, last in the form and stuck to the bottom edge while the form runs past the
 * screen. On a page it sits past the page padding so nothing shows under it; in a drawer, on the drawer's edge.
 */
export function SaveBar({ in: where = 'page', children }: { in?: 'page' | 'drawer'; children: ReactNode }) {
  return (
    <div
      className={
        where === 'page'
          ? 'sticky -bottom-4 z-10 flex flex-wrap items-center gap-2 border-t bg-background py-3 sm:-bottom-6'
          : 'sticky bottom-0 z-10 flex flex-wrap items-center gap-2 border-t bg-popover py-3'
      }
    >
      {children}
    </div>
  )
}

/** Save, unavailable while offline, until something changed, or for `reason`, each said. */
export function SaveButton({ busy, dirty, reason, onSave }: { busy: boolean; dirty: boolean; reason?: string; onSave?: () => void }) {
  const t = useT()
  const offlineReason = useOfflineReason()
  // With changes made, why they can't be saved yet is said beside Save, not only on hover.
  const held = offlineReason ?? (dirty ? reason : undefined)
  return (
    <>
      <UnavailableIf reason={held ?? (dirty ? undefined : t('admin.settings.noChanges'))}>
        {/* With onSave it saves a page of several forms; otherwise it submits its own. */}
        <Button type={onSave === undefined ? 'submit' : 'button'} disabled={busy} onClick={onSave}>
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
