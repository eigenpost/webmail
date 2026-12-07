/**
 * A menu as a bottom sheet, for touch: the same action groups the desktop menus build, in rows
 * a thumb can hit. A list to pick from (Move) opens as a second page in the same sheet instead
 * of a submenu, which a finger can't reach or keep open.
 */
import { Fragment, useEffect, useRef, useState } from 'react'
import { Dialog as DialogPrimitive } from '@base-ui/react/dialog'
import { ArrowLeftIcon, ChevronRightIcon } from 'lucide-react'
import type { MenuAction } from '@/components/action-menu'
import { Button } from '@eigenpost/ui/components/button'
import { Input } from '@eigenpost/ui/components/input'
import { Separator } from '@eigenpost/ui/components/separator'
import { Sheet, SheetContent, SheetTitle } from '@eigenpost/ui/components/sheet'
import { useT } from '@/i18n'
import { cn } from '@eigenpost/ui/lib/utils'

/** Above this many entries a page gets a search field: a long folder list is quicker to filter
 * than to scroll on a phone. */
const SEARCH_ABOVE = 8

const ROW =
  'flex min-h-12 w-full items-center gap-3 rounded-lg px-3 text-start text-base outline-none select-none hover:bg-accent focus-visible:bg-accent focus-visible:ring-2 focus-visible:ring-ring active:bg-accent disabled:pointer-events-none disabled:opacity-50 [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*=size-])]:size-5'

export function ActionSheet({
  open,
  onOpenChange,
  groups,
  title,
  startOn,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  groups: MenuAction[][]
  title?: string
  /** An action's id whose list to open on (a Move to button): Back then closes the sheet, since
   * there is no first page the person came from. */
  startOn?: string
}) {
  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent
        side="bottom"
        showCloseButton={false}
        className="motion-fade max-h-[85svh] gap-0 rounded-t-xl pb-[env(safe-area-inset-bottom)]"
        // React passes events up through the portal to whatever menu opened the sheet: a long press
        // in here would open that menu (or the folder area's New folder menu) behind it.
        onContextMenu={(event) => event.stopPropagation()}
      >
        {/* Mounted only while open, so every opening starts on the first page with an empty search. */}
        <Pages groups={groups} title={title} startOn={startOn} close={() => onOpenChange(false)} />
      </SheetContent>
    </Sheet>
  )
}

function Pages({
  groups,
  title,
  startOn,
  close,
}: {
  groups: MenuAction[][]
  title?: string
  startOn?: string
  close: () => void
}) {
  const t = useT()
  const [picking, setPicking] = useState<MenuAction | null>(
    () => groups.flat().find((action) => action.id === startOn && action.submenu !== undefined) ?? null,
  )
  const [query, setQuery] = useState('')
  // Which row to focus after a page change: the first entry going in, the opening action coming back.
  const returnTo = useRef<string | null>(null)
  const body = useRef<HTMLDivElement>(null)

  useEffect(() => {
    const root = body.current
    if (!root) return
    const id = returnTo.current
    const target =
      id === null
        ? root.querySelector<HTMLElement>('[data-sheet-row]:not([disabled])')
        : root.querySelector<HTMLElement>(`[data-sheet-row="${CSS.escape(id)}"]`)
    // The first page's initial focus is the dialog's own; this only moves it after a page change.
    if (picking !== null || id !== null) target?.focus()
  }, [picking])

  const run = (action: () => void) => {
    close()
    action()
  }

  if (picking?.submenu) {
    const entries = picking.submenu
    const needle = query.trim().toLocaleLowerCase()
    const shown = needle === '' ? entries : entries.filter((entry) => entry.label.toLocaleLowerCase().includes(needle))
    return (
      <>
        <div className="flex items-center gap-1 px-2 pt-2 pb-1">
          <Button
            type="button"
            variant="ghost"
            size="icon"
            className="size-11"
            aria-label={t('shell.paneToolbar.back')}
            onClick={() => {
              if (startOn !== undefined) {
                close()
                return
              }
              returnTo.current = picking.id
              setQuery('')
              setPicking(null)
            }}
          >
            <ArrowLeftIcon className="rtl:-scale-x-100" />
          </Button>
          <SheetTitle className="min-w-0 truncate">{picking.label}</SheetTitle>
        </div>
        {entries.length > SEARCH_ABOVE && (
          <div className="px-4 pb-2">
            <Input
              type="search"
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              placeholder={t('shell.shortcuts.search')}
              aria-label={t('shell.shortcuts.search')}
            />
          </div>
        )}
        <div ref={body} className="min-h-0 overflow-y-auto overscroll-contain px-2 pb-2">
          {shown.length === 0 ? (
            <p className="px-3 py-3 text-sm text-muted-foreground">{t('compose.contacts.noMatches')}</p>
          ) : (
            <div role="group" aria-label={picking.label} className="flex flex-col">
              {shown.map((entry) => (
                <button key={entry.id} type="button" data-sheet-row={entry.id} className={ROW} onClick={() => run(entry.run)}>
                  <span className="min-w-0 truncate">{entry.label}</span>
                </button>
              ))}
            </div>
          )}
        </div>
      </>
    )
  }

  const shown = groups.filter((group) => group.length > 0)
  return (
    <>
      {title !== undefined && <SheetTitle className="truncate px-5 pt-4 pb-1 text-sm text-muted-foreground">{title}</SheetTitle>}
      <div ref={body} className="min-h-0 overflow-y-auto overscroll-contain p-2">
        {shown.map((group, index) => (
          <Fragment key={group[0].id}>
            {index > 0 && <Separator className="my-1" />}
            <div role="group" className="flex flex-col">
              {group.map((action) => (
                <ActionRow
                  key={action.id}
                  action={action}
                  onRun={() => run(action.run)}
                  onOpenSubmenu={() => {
                    returnTo.current = null
                    setPicking(action)
                  }}
                />
              ))}
            </div>
          </Fragment>
        ))}
      </div>
      {/* For screen readers: the backdrop closes the sheet for a finger but can't be reached otherwise. */}
      <DialogPrimitive.Close className="sr-only">{t('common.close')}</DialogPrimitive.Close>
    </>
  )
}

function ActionRow({ action, onRun, onOpenSubmenu }: { action: MenuAction; onRun: () => void; onOpenSubmenu: () => void }) {
  if (action.unavailableReason !== undefined) {
    // Focusable rather than disabled, so a screen reader still reaches the reason.
    return (
      <button
        type="button"
        data-sheet-row={action.id}
        aria-disabled
        aria-description={action.unavailableReason}
        className={cn(ROW, 'cursor-not-allowed items-start py-2.5 hover:bg-transparent active:bg-transparent')}
      >
        {action.icon && <span className="mt-0.5 flex opacity-50">{action.icon}</span>}
        <span className="flex min-w-0 flex-col">
          <span className="opacity-50">{action.label}</span>
          <span className="text-xs text-muted-foreground">{action.unavailableReason}</span>
        </span>
      </button>
    )
  }
  const opensPage = action.submenu !== undefined
  return (
    <button
      type="button"
      data-sheet-row={action.id}
      disabled={action.disabled}
      aria-haspopup={opensPage ? 'true' : undefined}
      className={cn(ROW, action.destructive && 'text-destructive hover:bg-destructive/10 active:bg-destructive/10 focus-visible:bg-destructive/10')}
      onClick={opensPage ? onOpenSubmenu : onRun}
    >
      {action.icon}
      <span className="min-w-0 flex-1 truncate">{action.label}</span>
      {opensPage && <ChevronRightIcon className="text-muted-foreground rtl:-scale-x-100" />}
    </button>
  )
}
