/**
 * Every account's calendars: each one shown or hidden by its checkbox, drawn in its colour, with a
 * menu to rename, recolour or delete it, and New calendar… per account. A read-only calendar shows a
 * lock and no menu. The account's address heads its group only when there are several.
 */
import { useId, useState, type FormEvent } from 'react'
import { ChevronRightIcon, LockIcon, MoreHorizontalIcon, PaletteIcon, PencilIcon, PlusIcon, Trash2Icon } from 'lucide-react'
import type { Calendar } from '@imapio/api/types'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@imapio/ui/components/alert-dialog'
import { Button } from '@imapio/ui/components/button'
import { Checkbox } from '@imapio/ui/components/checkbox'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@imapio/ui/components/collapsible'
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@imapio/ui/components/dialog'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from '@imapio/ui/components/dropdown-menu'
import { Input } from '@imapio/ui/components/input'
import { Label } from '@imapio/ui/components/label'
import { UnavailableMenuItem } from '@imapio/ui/components/unavailable'
import { useNotify } from '@imapio/ui/lib/notify'
import { cn } from '@imapio/ui/lib/utils'
import { useCalendar, type AccountCalendars } from '@/context/calendar-context'
import { useT } from '@/i18n'
import { ApiError } from '@/lib/api'
import { calendarKey } from '@/lib/calendar-dates'
import { DEFAULT_CALENDAR_COLOUR, SWATCHES } from './colours'

type Editing = { kind: 'new'; accountId: string } | { kind: 'rename'; accountId: string; calendar: Calendar }

export function CalendarList({ defaultOpen = false }: { defaultOpen?: boolean }) {
  const t = useT()
  const notify = useNotify()
  const { accounts, hidden, setHidden, updateCalendar, deleteCalendar } = useCalendar()
  const [editing, setEditing] = useState<Editing | null>(null)
  const [deleting, setDeleting] = useState<{ accountId: string; calendar: Calendar } | null>(null)
  const [deletePending, setDeletePending] = useState(false)
  const withCalendars = accounts.filter((account) => account.status === 'ready')
  const several = withCalendars.length > 1

  async function recolour(accountId: string, calendar: Calendar, colour: string) {
    try {
      await updateCalendar(accountId, calendar.id, { name: calendar.name, color: colour })
    } catch (err) {
      notify({ tone: 'danger', text: err instanceof Error ? err.message : String(err) })
    }
  }

  async function confirmDelete() {
    if (deleting === null) return
    setDeletePending(true)
    try {
      await deleteCalendar(deleting.accountId, deleting.calendar.id)
      setDeleting(null)
    } catch (err) {
      notify({ tone: 'danger', text: err instanceof ApiError || err instanceof Error ? err.message : String(err) })
    } finally {
      setDeletePending(false)
    }
  }

  return (
    <Collapsible defaultOpen={defaultOpen} className="flex flex-col">
      <CollapsibleTrigger
        render={
          <Button
            type="button"
            variant="ghost"
            size="sm"
            className="group/calendars w-full justify-start gap-1.5 px-1 text-sm font-medium"
          />
        }
      >
        <ChevronRightIcon className="text-muted-foreground transition-transform group-data-panel-open/calendars:rotate-90 rtl:-scale-x-100 rtl:group-data-panel-open/calendars:-rotate-90" />
        {t('calendar.list.title')}
      </CollapsibleTrigger>
      <CollapsibleContent className="flex flex-col gap-3 pt-1">
        {withCalendars.map((account) => (
          <AccountGroup
            key={account.accountId}
            account={account}
            heading={several}
            hidden={hidden}
            onToggle={(calendar, shown) => setHidden(account.accountId, calendar.id, !shown)}
            onRename={(calendar) => setEditing({ kind: 'rename', accountId: account.accountId, calendar })}
            onRecolour={(calendar, colour) => void recolour(account.accountId, calendar, colour)}
            onDelete={(calendar) => setDeleting({ accountId: account.accountId, calendar })}
            onNew={() => setEditing({ kind: 'new', accountId: account.accountId })}
          />
        ))}
      </CollapsibleContent>
      {editing !== null && <CalendarDialog editing={editing} onClose={() => setEditing(null)} />}
      <AlertDialog
        open={deleting !== null}
        onOpenChange={(open) => {
          if (!open && !deletePending) setDeleting(null)
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t('calendar.dialog.deleteTitle', { name: deleting?.calendar.name ?? '' })}</AlertDialogTitle>
            <AlertDialogDescription>{t('calendar.dialog.deleteText')}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={deletePending}>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction variant="destructive" disabled={deletePending} onClick={() => void confirmDelete()}>
              {t('common.delete')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </Collapsible>
  )
}

function AccountGroup({
  account,
  heading,
  hidden,
  onToggle,
  onRename,
  onRecolour,
  onDelete,
  onNew,
}: {
  account: AccountCalendars
  heading: boolean
  hidden: ReadonlySet<string>
  onToggle: (calendar: Calendar, shown: boolean) => void
  onRename: (calendar: Calendar) => void
  onRecolour: (calendar: Calendar, colour: string) => void
  onDelete: (calendar: Calendar) => void
  onNew: () => void
}) {
  const t = useT()
  const headingId = useId()
  const writable = account.calendars.filter((calendar) => !calendar.readOnly).length
  return (
    <section aria-labelledby={heading ? headingId : undefined} className="flex flex-col">
      {heading && (
        <h4 id={headingId} className="truncate px-1 pb-1 text-xs text-muted-foreground">
          {account.address}
        </h4>
      )}
      <ul className="flex flex-col">
        {account.calendars.map((calendar) => (
          <CalendarRow
            key={calendar.id}
            calendar={calendar}
            shown={!hidden.has(calendarKey(account.accountId, calendar.id))}
            last={!calendar.readOnly && writable <= 1}
            onToggle={(shown) => onToggle(calendar, shown)}
            onRename={() => onRename(calendar)}
            onRecolour={(colour) => onRecolour(calendar, colour)}
            onDelete={() => onDelete(calendar)}
          />
        ))}
      </ul>
      <Button type="button" variant="ghost" size="sm" className="justify-start gap-2 px-1 text-muted-foreground" onClick={onNew}>
        <PlusIcon />
        {t('calendar.list.new')}
      </Button>
    </section>
  )
}

function CalendarRow({
  calendar,
  shown,
  last,
  onToggle,
  onRename,
  onRecolour,
  onDelete,
}: {
  calendar: Calendar
  shown: boolean
  last: boolean
  onToggle: (shown: boolean) => void
  onRename: () => void
  onRecolour: (colour: string) => void
  onDelete: () => void
}) {
  const t = useT()
  const id = useId()
  const colour = calendar.color || DEFAULT_CALENDAR_COLOUR
  return (
    <li className="flex min-h-8 items-center gap-2 rounded-lg px-1 hover:bg-muted/60 pointer-coarse:min-h-11">
      <Checkbox
        id={id}
        checked={shown}
        onCheckedChange={(checked) => onToggle(checked)}
        className="data-checked:text-white"
        style={{ borderColor: colour, ...(shown ? { backgroundColor: colour } : {}) }}
      />
      <Label htmlFor={id} dir="auto" className="min-w-0 flex-1 truncate py-1.5 font-normal bidi-start">
        {calendar.name}
      </Label>
      {calendar.readOnly ? (
        <LockIcon role="img" aria-label={t('calendar.list.readOnly')} className="me-1.5 size-3.5 shrink-0 text-muted-foreground" />
      ) : (
        <DropdownMenu>
          <DropdownMenuTrigger
            render={
              <Button
                type="button"
                variant="ghost"
                size="icon-xs"
                aria-label={t('calendar.list.actions', { name: calendar.name })}
                className="text-muted-foreground"
              />
            }
          >
            <MoreHorizontalIcon />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="min-w-44">
            <DropdownMenuItem onClick={onRename}>
              <PencilIcon />
              {t('calendar.list.rename')}
            </DropdownMenuItem>
            <DropdownMenuSub>
              <DropdownMenuSubTrigger>
                <PaletteIcon />
                {t('calendar.list.colour')}
              </DropdownMenuSubTrigger>
              <DropdownMenuSubContent>
                <DropdownMenuRadioGroup value={colour} onValueChange={(value: string) => onRecolour(value)}>
                  {SWATCHES.map((swatch) => (
                    <DropdownMenuRadioItem key={swatch.colour} value={swatch.colour}>
                      <span aria-hidden="true" className="size-3.5 rounded-full" style={{ backgroundColor: swatch.colour }} />
                      {t(swatch.name)}
                    </DropdownMenuRadioItem>
                  ))}
                </DropdownMenuRadioGroup>
              </DropdownMenuSubContent>
            </DropdownMenuSub>
            <DropdownMenuSeparator />
            {last ? (
              <UnavailableMenuItem reason={t('calendar.list.lastCalendar')} icon={<Trash2Icon />}>
                {t('calendar.list.delete')}
              </UnavailableMenuItem>
            ) : (
              <DropdownMenuItem variant="destructive" onClick={onDelete}>
                <Trash2Icon />
                {t('calendar.list.delete')}
              </DropdownMenuItem>
            )}
          </DropdownMenuContent>
        </DropdownMenu>
      )}
    </li>
  )
}

/** New calendar… and Rename…: a name and a colour. */
function CalendarDialog({ editing, onClose }: { editing: Editing; onClose: () => void }) {
  const t = useT()
  const formId = useId()
  const { createCalendar, updateCalendar } = useCalendar()
  const [name, setName] = useState(editing.kind === 'rename' ? editing.calendar.name : '')
  const [colour, setColour] = useState(editing.kind === 'rename' ? editing.calendar.color : DEFAULT_CALENDAR_COLOUR)
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<string | null>(null)

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const trimmed = name.trim()
    if (trimmed === '') return
    setPending(true)
    setError(null)
    try {
      if (editing.kind === 'new') await createCalendar(editing.accountId, { name: trimmed, color: colour })
      else await updateCalendar(editing.accountId, editing.calendar.id, { name: trimmed, color: colour })
      onClose()
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    } finally {
      setPending(false)
    }
  }

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !pending) onClose()
      }}
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{editing.kind === 'new' ? t('calendar.dialog.newCalendar') : t('calendar.dialog.renameCalendar')}</DialogTitle>
        </DialogHeader>
        {error !== null && (
          <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
            {error}
          </div>
        )}
        <form id={formId} className="flex flex-col gap-4" onSubmit={(event) => void submit(event)}>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${formId}-name`}>{t('calendar.dialog.name')}</Label>
            <Input
              id={`${formId}-name`}
              required
              autoFocus
              maxLength={100}
              value={name}
              onChange={(event) => setName(event.target.value)}
              disabled={pending}
            />
          </div>
          <fieldset className="flex flex-col gap-1.5">
            <legend className="mb-1.5 text-sm font-medium">{t('calendar.dialog.colour')}</legend>
            <div className="flex flex-wrap gap-2">
              {SWATCHES.map((swatch) => (
                <label
                  key={swatch.colour}
                  className={cn(
                    'relative flex size-7 cursor-pointer items-center justify-center rounded-full ring-offset-2 ring-offset-popover has-checked:ring-2 has-checked:ring-foreground has-focus-visible:ring-2 has-focus-visible:ring-ring pointer-coarse:size-11',
                  )}
                >
                  <input
                    type="radio"
                    name={`${formId}-colour`}
                    value={swatch.colour}
                    checked={colour.toLowerCase() === swatch.colour}
                    onChange={() => setColour(swatch.colour)}
                    disabled={pending}
                    className="sr-only"
                  />
                  <span aria-hidden="true" className="size-6 rounded-full" style={{ backgroundColor: swatch.colour }} />
                  <span className="sr-only">{t(swatch.name)}</span>
                </label>
              ))}
            </div>
          </fieldset>
        </form>
        <DialogFooter>
          <Button type="submit" form={formId} disabled={pending || name.trim() === ''}>
            {editing.kind === 'new' ? t('calendar.dialog.create') : t('common.save')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
