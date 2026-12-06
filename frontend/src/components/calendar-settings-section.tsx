/**
 * Settings → Calendar: how new events start and whether reminders show, for every account alike;
 * then each account's calendars (show or hide, the default new events go to, add, rename,
 * recolour, delete) and what a phone's calendar app needs to sync with it.
 *
 * The calendars are the ones the calendar provider already loaded; a change made here goes into
 * that list at once, so the sheet and the page draw it without asking the server again.
 */
import { Fragment, useId, useState, type FormEvent } from 'react'
import { CopyIcon, MoreHorizontalIcon, PaletteIcon, PencilIcon, StarIcon, Trash2Icon } from 'lucide-react'
import type { Calendar, CalendarSync, EventColor } from '@imapio/api/types'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@imapio/ui/components/alert-dialog'
import { Button } from '@imapio/ui/components/button'
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@imapio/ui/components/dialog'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@imapio/ui/components/dropdown-menu'
import { Input } from '@imapio/ui/components/input'
import { Label } from '@imapio/ui/components/label'
import { Notice } from '@imapio/ui/components/notice'
import { Skeleton } from '@imapio/ui/components/skeleton'
import { Switch } from '@imapio/ui/components/switch'
import { Unavailable, UnavailableIf, UnavailableMenuItem } from '@imapio/ui/components/unavailable'
import { useCopyText } from '@imapio/ui/hooks/use-copy-text'
import { useTouch } from '@imapio/ui/hooks/use-touch'
import { useNotify } from '@imapio/ui/lib/notify'
import { ActionMenu, type MenuAction } from '@/components/action-menu'
import { ActionSheet } from '@/components/action-sheet'
import { defaultCalendar } from '@/components/calendar/calendar-hooks'
import { eventColour, SWATCHES } from '@/components/calendar/colours'
import { PreferenceChoiceGroup } from '@/components/preference-choice-group'
import { useCalendar, type AccountCalendars } from '@/context/calendar-context'
import { useOfflineReason } from '@/context/connection-context'
import { usePreferences } from '@/context/preferences-context'
import { t as translate, useT } from '@/i18n'
import { ApiError, createCalendar, deleteCalendar, updateCalendar } from '@/lib/api'
import { choice, ON_OFF, type Choice } from '@/lib/preference-choices'
import { calendarDefaultKey, calendarDefaultOf, calendarHiddenKey, calendarHiddenOf } from '@/lib/preferences'

/** The contract's longest calendar name. */
const NAME_MAX = 100

const WEEK_STARTS: Array<Choice<'calendarWeekStart'>> = [
  choice('locale', 'settings.calendar.weekStart.locale'),
  choice('monday', 'settings.calendar.weekStart.monday'),
  choice('sunday', 'settings.calendar.weekStart.sunday'),
  choice('saturday', 'settings.calendar.weekStart.saturday'),
]

const EVENT_LENGTHS: Array<Choice<'calendarEventMinutes'>> = [
  choice(15, 'settings.calendar.eventMinutes.minutes', { count: 15 }),
  choice(30, 'settings.calendar.eventMinutes.minutes', { count: 30 }),
  choice(60, 'settings.calendar.eventMinutes.hours', { count: 1 }),
  choice(120, 'settings.calendar.eventMinutes.hours', { count: 2 }),
]

// The event editor's own labels, so the default reads the way the editor shows it.
const REMINDERS: Array<Choice<'calendarReminder'>> = [
  choice(-1, 'calendar.editor.reminderNone'),
  choice(5, 'calendar.editor.reminderMinutes', { count: 5 }),
  choice(10, 'calendar.editor.reminderMinutes', { count: 10 }),
  choice(30, 'calendar.editor.reminderMinutes', { count: 30 }),
  choice(60, 'calendar.editor.reminderHours', { count: 1 }),
]

/** What the calendar dialog edits: a new calendar of an account, or one of its calendars. */
type Editing = { accountId: string; calendar: Calendar | null; focus: 'name' | 'color' } | null

function message(err: unknown): string {
  if (err instanceof ApiError && err.code === 'calendar_kept') return translate('settings.calendar.kept')
  return err instanceof ApiError && err.message ? err.message : translate('settings.shared.somethingWrong')
}

export function CalendarSettingsSection() {
  const t = useT()
  const { accounts, updateCalendars, eventsChanged } = useCalendar()
  const { preferences, setPreference } = usePreferences()
  const notify = useNotify()
  const [editing, setEditing] = useState<Editing>(null)
  const [deleting, setDeleting] = useState<{ accountId: string; calendar: Calendar } | null>(null)

  async function confirmDelete() {
    const target = deleting
    setDeleting(null)
    if (target === null) return
    const { accountId, calendar } = target
    try {
      await deleteCalendar(accountId, calendar.id)
    } catch (err) {
      notify({ tone: 'danger', text: message(err) })
      return
    }
    updateCalendars(accountId, (calendars) => calendars.filter((entry) => entry.id !== calendar.id))
    // The first writable calendar left becomes the default by itself once the choice is gone.
    if (calendarDefaultOf(preferences, accountId) === calendar.id) setPreference(calendarDefaultKey(accountId), null)
    const hidden = calendarHiddenOf(preferences, accountId)
    if (hidden.includes(calendar.id)) {
      const rest = hidden.filter((id) => id !== calendar.id)
      setPreference(calendarHiddenKey(accountId), rest.length === 0 ? null : rest)
    }
    eventsChanged()
  }

  return (
    <div className="flex max-w-2xl flex-col gap-6">
      <h2 className="text-lg font-semibold">{t('settings.section.calendar')}</h2>
      <PreferenceChoiceGroup field="calendarWeekStart" label={t('settings.calendar.weekStart.label')} choices={WEEK_STARTS} />
      <PreferenceChoiceGroup field="calendarEventMinutes" label={t('settings.calendar.eventMinutes.label')} choices={EVENT_LENGTHS} />
      <PreferenceChoiceGroup field="calendarReminder" label={t('calendar.editor.reminder')} choices={REMINDERS} />
      <PreferenceChoiceGroup field="calendarReminders" label={t('settings.calendar.reminders.label')} choices={ON_OFF} />

      {accounts.length === 0 && (
        <div className="flex flex-col gap-1 border-t pt-6" aria-busy="true">
          <Skeleton className="h-11 rounded-lg" />
          <Skeleton className="h-11 rounded-lg" />
        </div>
      )}
      {accounts.map((account) => (
        <AccountBlock
          key={account.accountId}
          account={account}
          onAdd={() => setEditing({ accountId: account.accountId, calendar: null, focus: 'name' })}
          onEdit={(calendar, focus) => setEditing({ accountId: account.accountId, calendar, focus })}
          onDelete={(calendar) => setDeleting({ accountId: account.accountId, calendar })}
        />
      ))}

      {editing !== null && (
        <CalendarDialog
          editing={editing}
          onClose={() => setEditing(null)}
          onSaved={(saved) => {
            const { accountId, calendar } = editing
            setEditing(null)
            updateCalendars(accountId, (calendars) =>
              calendar === null ? [...calendars, saved] : calendars.map((entry) => (entry.id === saved.id ? saved : entry)),
            )
          }}
        />
      )}

      <AlertDialog
        open={deleting !== null}
        onOpenChange={(open) => {
          if (!open) setDeleting(null)
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle className="wrap-break-word">
              {t('settings.calendar.deleteConfirm', { name: deleting?.calendar.name ?? '' })}
            </AlertDialogTitle>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction variant="destructive" onClick={() => void confirmDelete()}>
              {t('common.delete')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
}

/** One account: its calendars, Add calendar… and phone sync. */
function AccountBlock({
  account,
  onAdd,
  onEdit,
  onDelete,
}: {
  account: AccountCalendars
  onAdd: () => void
  onEdit: (calendar: Calendar, focus: 'name' | 'color') => void
  onDelete: (calendar: Calendar) => void
}) {
  const t = useT()
  const headingId = useId()
  const { retryAccount } = useCalendar()
  const { preferences, setPreference } = usePreferences()
  const { accountId, address, status, calendars } = account
  const target = defaultCalendar(calendars, calendarDefaultOf(preferences, accountId))
  const hidden = calendarHiddenOf(preferences, accountId)
  const writableCount = calendars.filter((calendar) => !calendar.readOnly).length

  function setShown(calendar: Calendar, shown: boolean) {
    const next = shown ? hidden.filter((id) => id !== calendar.id) : [...hidden, calendar.id]
    setPreference(calendarHiddenKey(accountId), next.length === 0 ? null : next)
  }

  let body
  if (status === 'unavailable') {
    body = (
      <>
        <p className="text-sm text-muted-foreground">{t('calendar.sheet.unavailable')}</p>
        <Unavailable reason={t('calendar.sheet.unavailable')}>
          <Button type="button" variant="ghost" className="self-start">
            {t('settings.calendar.add')}
          </Button>
        </Unavailable>
      </>
    )
  } else if (calendars.length === 0 && status === 'error') {
    body = (
      <p role="alert" className="flex flex-wrap items-center gap-x-2 text-sm text-muted-foreground">
        <span>{t('settings.calendar.loadFailed')}</span>
        <Button type="button" variant="link" size="sm" className="h-auto p-0" onClick={() => retryAccount(accountId)}>
          {t('calendar.agenda.tryAgain')}
        </Button>
      </p>
    )
  } else if (calendars.length === 0) {
    body = (
      <div className="flex flex-col gap-1" aria-busy="true">
        <Skeleton className="h-11 rounded-lg" />
        <Skeleton className="h-11 rounded-lg" />
      </div>
    )
  } else {
    body = (
      <>
        <ul className="flex flex-col">
          {calendars.map((calendar) => (
            <CalendarRow
              key={calendar.id}
              calendar={calendar}
              isDefault={calendar.id === target?.id}
              last={!calendar.readOnly && writableCount === 1}
              shown={!hidden.includes(calendar.id)}
              onShownChange={(shown) => setShown(calendar, shown)}
              onEdit={(focus) => onEdit(calendar, focus)}
              onMakeDefault={() => setPreference(calendarDefaultKey(accountId), calendar.id)}
              onDelete={() => onDelete(calendar)}
            />
          ))}
        </ul>
        <Button type="button" variant="ghost" className="self-start" onClick={onAdd}>
          {t('settings.calendar.add')}
        </Button>
        {account.sync !== null && <PhoneSync sync={account.sync} />}
      </>
    )
  }

  return (
    <section aria-labelledby={headingId} className="flex min-w-0 flex-col gap-3 border-t pt-6">
      <h3 id={headingId} className="truncate text-sm font-semibold" title={address}>
        {address}
      </h3>
      {body}
    </section>
  )
}

function CalendarRow({
  calendar,
  isDefault,
  last,
  shown,
  onShownChange,
  onEdit,
  onMakeDefault,
  onDelete,
}: {
  calendar: Calendar
  isDefault: boolean
  /** The account's only writable calendar, which can't be deleted. */
  last: boolean
  shown: boolean
  onShownChange: (shown: boolean) => void
  onEdit: (focus: 'name' | 'color') => void
  onMakeDefault: () => void
  onDelete: () => void
}) {
  const t = useT()
  const readOnly = calendar.readOnly ? t('settings.calendar.readOnly') : undefined
  const groups: MenuAction[][] = [
    [
      { id: 'rename', label: t('settings.calendar.rename'), icon: <PencilIcon />, run: () => onEdit('name'), unavailableReason: readOnly },
      { id: 'colour', label: t('settings.calendar.colour'), icon: <PaletteIcon />, run: () => onEdit('color'), unavailableReason: readOnly },
      ...(isDefault
        ? []
        : [{ id: 'default', label: t('settings.calendar.makeDefault'), icon: <StarIcon />, run: onMakeDefault, unavailableReason: readOnly }]),
    ],
    [
      {
        id: 'delete',
        label: t('settings.shared.deleteEllipsis'),
        icon: <Trash2Icon />,
        destructive: true,
        run: onDelete,
        unavailableReason: readOnly ?? (last ? t('settings.calendar.lastCalendar') : undefined),
      },
    ],
  ]

  return (
    <ActionMenu groups={groups}>
      <li className="flex min-h-11 min-w-0 items-center gap-3">
        <span aria-hidden="true" className="size-3 shrink-0 rounded-full" style={{ backgroundColor: eventColour(calendar.color) }} />
        <span className="flex min-w-0 flex-1 items-baseline gap-2">
          <span dir="auto" className="truncate text-sm" title={calendar.name}>
            {calendar.name}
          </span>
          {calendar.readOnly ? (
            <span className="shrink-0 text-xs text-muted-foreground">{t('settings.calendar.readOnly')}</span>
          ) : (
            isDefault && <span className="shrink-0 text-xs text-muted-foreground">{t('settings.calendar.default')}</span>
          )}
        </span>
        <Switch aria-label={t('settings.calendar.show', { name: calendar.name })} checked={shown} onCheckedChange={onShownChange} />
        <RowMenu label={calendar.name} groups={groups} />
      </li>
    </ActionMenu>
  )
}

/** A row's actions behind its "…" button: a sheet for a finger, a dropdown for a mouse. */
function RowMenu({ label, groups }: { label: string; groups: MenuAction[][] }) {
  const t = useT()
  const touch = useTouch()
  const [sheetOpen, setSheetOpen] = useState(false)
  const name = t('settings.calendar.moreActions', { name: label })
  if (touch) {
    return (
      <>
        <Button
          type="button"
          variant="ghost"
          size="icon"
          aria-label={name}
          aria-haspopup="dialog"
          className="shrink-0 text-muted-foreground"
          onClick={() => setSheetOpen(true)}
        >
          <MoreHorizontalIcon />
        </Button>
        <ActionSheet open={sheetOpen} onOpenChange={setSheetOpen} groups={groups} title={label} />
      </>
    )
  }
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={
          <Button type="button" variant="ghost" size="icon" aria-label={name} className="shrink-0 text-muted-foreground">
            <MoreHorizontalIcon />
          </Button>
        }
      />
      <DropdownMenuContent align="end" className="w-auto">
        {groups.map((group, index) => (
          <Fragment key={group[0].id}>
            {index > 0 && <DropdownMenuSeparator />}
            {group.map((action) =>
              action.unavailableReason !== undefined ? (
                <UnavailableMenuItem key={action.id} reason={action.unavailableReason} icon={action.icon}>
                  {action.label}
                </UnavailableMenuItem>
              ) : (
                <DropdownMenuItem key={action.id} variant={action.destructive ? 'destructive' : 'default'} onClick={action.run}>
                  {action.icon}
                  {action.label}
                </DropdownMenuItem>
              ),
            )}
          </Fragment>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

/** The address and user name a phone's calendar app asks for, each with a copy button. */
function PhoneSync({ sync }: { sync: CalendarSync }) {
  const t = useT()
  return (
    <div className="flex flex-col gap-2 pt-2">
      <span className="text-sm font-medium">{t('settings.calendar.phoneSync')}</span>
      <CopyRow label={t('settings.calendar.address')} copyLabel={t('settings.shared.copyAddress')} value={sync.url} />
      <CopyRow label={t('settings.calendar.username')} copyLabel={t('settings.calendar.copyUsername')} value={sync.username} />
    </div>
  )
}

function CopyRow({ label, copyLabel, value }: { label: string; copyLabel: string; value: string }) {
  const id = useId()
  const copy = useCopyText()
  return (
    <div className="flex flex-col gap-1.5 sm:flex-row sm:items-center sm:gap-3">
      <Label htmlFor={id} className="font-normal text-muted-foreground sm:w-24 sm:shrink-0">
        {label}
      </Label>
      <div className="flex min-w-0 flex-1 items-center gap-1">
        <Input id={id} readOnly dir="ltr" value={value} className="min-w-0 flex-1" onFocus={(event) => event.target.select()} />
        <Button type="button" variant="ghost" size="icon" aria-label={copyLabel} className="shrink-0" onClick={() => void copy(value)}>
          <CopyIcon />
        </Button>
      </div>
    </div>
  )
}

/** Add, rename or recolour one calendar: its name and one of the eight colours. */
function CalendarDialog({
  editing,
  onClose,
  onSaved,
}: {
  editing: NonNullable<Editing>
  onClose: () => void
  onSaved: (calendar: Calendar) => void
}) {
  const t = useT()
  const formId = useId()
  const offlineReason = useOfflineReason()
  const { accountId, calendar, focus } = editing
  const [name, setName] = useState(calendar?.name ?? '')
  // A new calendar starts blue; one without a colour shows as blue, which it is drawn in.
  const [color, setColor] = useState<EventColor>(calendar?.color ?? 'blue')
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [fieldErrors, setFieldErrors] = useState<{ name?: string; color?: string }>({})

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (pending) return
    const trimmed = name.trim()
    if (trimmed === '') {
      setFieldErrors({ name: t('calendar.error.required') })
      return
    }
    setPending(true)
    setError(null)
    setFieldErrors({})
    try {
      if (calendar === null) {
        onSaved(await createCalendar(accountId, { name: trimmed, color }))
        return
      }
      // Only what changed, so a calendar with no colour keeps none when only renamed.
      const changes = {
        ...(trimmed !== calendar.name ? { name: trimmed } : {}),
        ...(color !== (calendar.color ?? 'blue') ? { color } : {}),
      }
      onSaved(Object.keys(changes).length === 0 ? calendar : await updateCalendar(accountId, calendar.id, changes))
    } catch (err) {
      if (err instanceof ApiError && err.code === 'invalid_request' && (err.field === 'name' || err.field === 'color')) {
        setFieldErrors({ [err.field]: err.message })
      } else {
        setError(message(err))
      }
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
          <DialogTitle>{calendar === null ? t('settings.calendar.addTitle') : t('settings.calendar.editTitle')}</DialogTitle>
        </DialogHeader>
        <form id={formId} className="flex flex-col gap-4" noValidate onSubmit={(event) => void submit(event)}>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${formId}-name`}>{t('settings.calendar.name')}</Label>
            <Input
              id={`${formId}-name`}
              dir="auto"
              required
              maxLength={NAME_MAX}
              autoFocus={focus === 'name'}
              value={name}
              disabled={pending}
              aria-invalid={fieldErrors.name !== undefined || undefined}
              aria-describedby={fieldErrors.name !== undefined ? `${formId}-name-error` : undefined}
              onChange={(event) => setName(event.target.value)}
            />
            {fieldErrors.name !== undefined && (
              <p id={`${formId}-name-error`} className="text-sm text-destructive">
                {fieldErrors.name}
              </p>
            )}
          </div>
          <fieldset disabled={pending} className="flex flex-col gap-1.5">
            <legend className="mb-1.5 text-sm font-medium">{t('calendar.editor.colour')}</legend>
            <div className="flex flex-wrap gap-2">
              {SWATCHES.map((swatch) => (
                <label
                  key={swatch.name}
                  className="relative flex size-7 cursor-pointer items-center justify-center rounded-full ring-offset-2 ring-offset-popover has-checked:ring-2 has-checked:ring-foreground has-focus-visible:ring-2 has-focus-visible:ring-ring has-disabled:cursor-default pointer-coarse:size-11"
                >
                  <input
                    type="radio"
                    name={`${formId}-color`}
                    value={swatch.name}
                    checked={color === swatch.name}
                    autoFocus={focus === 'color' && color === swatch.name}
                    onChange={() => setColor(swatch.name)}
                    className="sr-only"
                  />
                  <span aria-hidden="true" className="size-6 rounded-full" style={{ backgroundColor: swatch.colour }} />
                  <span className="sr-only">{t(swatch.label)}</span>
                </label>
              ))}
            </div>
            {fieldErrors.color !== undefined && <p className="text-sm text-destructive">{fieldErrors.color}</p>}
          </fieldset>
        </form>
        {error !== null && <Notice tone="danger">{error}</Notice>}
        <DialogFooter>
          <Button type="button" variant="outline" disabled={pending} onClick={onClose}>
            {t('common.cancel')}
          </Button>
          <UnavailableIf reason={offlineReason}>
            <Button type="submit" form={formId} disabled={pending}>
              {pending ? t('settings.shared.saving') : t('common.save')}
            </Button>
          </UnavailableIf>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
