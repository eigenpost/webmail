/**
 * Settings → Calendar: the day weeks start on, for every account alike; then each mail account's and
 * each linked calendar account's calendars (show or hide, the default new events go to, add, rename,
 * recolour, delete, import, export), what a phone needs to sync with a mail account, and the
 * subscriptions to calendar links.
 *
 * The calendars are the ones the calendar provider already loaded; a change made here goes into
 * that list at once, so the sheet and the page draw it without asking the server again.
 */
import { Fragment, useEffect, useId, useMemo, useRef, useState } from 'react'
import {
  ChevronRightIcon,
  CopyIcon,
  DownloadIcon,
  KeyRoundIcon,
  MoreHorizontalIcon,
  PaletteIcon,
  PencilIcon,
  StarIcon,
  Trash2Icon,
  UploadIcon,
} from 'lucide-react'
import QRCode from 'qrcode'
import { useProviderReturn } from '@/components/account-settings-section'
import type {
  Calendar,
  CalendarImportResult,
  CalendarLink,
  CalendarPhoneLink,
  CalendarSubscription,
  CalendarSync,
} from '@eigenpost/api/types'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@eigenpost/ui/components/alert-dialog'
import { Button } from '@eigenpost/ui/components/button'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@eigenpost/ui/components/collapsible'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@eigenpost/ui/components/dropdown-menu'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { Switch } from '@eigenpost/ui/components/switch'
import { Unavailable, UnavailableIf, UnavailableMenuItem } from '@eigenpost/ui/components/unavailable'
import { useCopyText } from '@eigenpost/ui/hooks/use-copy-text'
import { useTouch } from '@eigenpost/ui/hooks/use-touch'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { ActionMenu, type MenuAction } from '@/components/action-menu'
import { CreateAppPasswordDialog } from '@/components/app-passwords'
import { ActionSheet } from '@/components/action-sheet'
import { defaultCalendar } from '@/components/calendar/calendar-hooks'
import { eventColour } from '@/components/calendar/colours'
import {
  CalendarDialog,
  ImportResultDialog,
  LinkDialog,
  PasswordDialog,
  SubscriptionDialog,
  type CalendarEditing,
} from '@/components/calendar-settings-dialogs'
import { PreferenceChoiceGroup } from '@/components/preference-choice-group'
import { ownerOf, useCalendar, type CalendarSource } from '@/context/calendar-context'
import { usePreferences } from '@/context/preferences-context'
import { useT } from '@/i18n'
import { useAppPasswordList } from '@/hooks/use-app-password-list'
import {
  calendarExportUrl,
  deleteCalendar,
  deleteCalendarLink,
  deleteCalendarSubscription,
  downloadAuthorizedFile,
  importCalendar,
  requestCalendarAccess,
  requestPhoneLink,
} from '@/lib/api'
import { calendarErrorMessage } from '@/lib/calendar-errors'
import { choice, type Choice } from '@/lib/preference-choices'
import { calendarDefaultKey, calendarDefaultOf, calendarHiddenKey, calendarHiddenOf } from '@/lib/preferences'

const WEEK_STARTS: Array<Choice<'calendarWeekStart'>> = [
  choice('monday', 'settings.calendar.weekStart.monday'),
  choice('sunday', 'settings.calendar.weekStart.sunday'),
  choice('saturday', 'settings.calendar.weekStart.saturday'),
]

/** The contract's limits: linked calendar accounts and subscriptions per person. */
const MOST_LINKS = 10
const MOST_SUBSCRIPTIONS = 20

/** What a calendar's row acts on: the calendar and the source it is in. */
interface Target {
  source: CalendarSource
  calendar: Calendar
}

export function CalendarSettingsSection() {
  const t = useT()
  // Allowing Google calendar access comes back here; the page loads afresh, so only a failure needs telling.
  useProviderReturn()
  const { sources, extrasLoaded, updateCalendars, eventsChanged, linkSaved, subscriptionSaved, sourceRemoved } = useCalendar()
  const { preferences, setPreference } = usePreferences()
  const notify = useNotify()
  const [editing, setEditing] = useState<CalendarEditing | null>(null)
  const [deleting, setDeleting] = useState<Target | null>(null)
  const [linking, setLinking] = useState(false)
  const [passwordFor, setPasswordFor] = useState<CalendarLink | null>(null)
  const [removing, setRemoving] = useState<CalendarSource | null>(null)
  const [subscribing, setSubscribing] = useState<{ subscription: CalendarSubscription | null } | null>(null)
  const [importResult, setImportResult] = useState<CalendarImportResult | null>(null)
  const fileRef = useRef<HTMLInputElement>(null)
  const importTarget = useRef<Target | null>(null)

  const accounts = sources.filter((source) => source.kind === 'account')
  const links = sources.filter((source) => source.kind === 'link')
  const subscriptions = sources.filter((source) => source.kind === 'subscription')

  async function confirmDelete() {
    const target = deleting
    setDeleting(null)
    if (target === null) return
    const { source, calendar } = target
    try {
      await deleteCalendar(ownerOf(source), calendar.id)
    } catch (err) {
      notify({ tone: 'danger', text: calendarErrorMessage(err) })
      return
    }
    updateCalendars(source.id, (calendars) => calendars.filter((entry) => entry.id !== calendar.id))
    // The first writable calendar left becomes the default by itself once the choice is gone.
    if (calendarDefaultOf(preferences, source.id) === calendar.id) setPreference(calendarDefaultKey(source.id), null)
    const hidden = calendarHiddenOf(preferences, source.id)
    if (hidden.includes(calendar.id)) {
      const rest = hidden.filter((id) => id !== calendar.id)
      setPreference(calendarHiddenKey(source.id), rest.length === 0 ? null : rest)
    }
    eventsChanged()
  }

  async function confirmRemove() {
    const source = removing
    setRemoving(null)
    if (source === null) return
    try {
      if (source.kind === 'link') await deleteCalendarLink(source.id)
      else await deleteCalendarSubscription(source.id)
    } catch (err) {
      notify({ tone: 'danger', text: calendarErrorMessage(err) })
      return
    }
    sourceRemoved(source.id)
    // Its choices go with it, so the preferences don't keep ids nothing uses.
    if (calendarDefaultOf(preferences, source.id) !== null) setPreference(calendarDefaultKey(source.id), null)
    if (calendarHiddenOf(preferences, source.id).length > 0) setPreference(calendarHiddenKey(source.id), null)
    eventsChanged()
  }

  function chooseImport(target: Target) {
    importTarget.current = target
    fileRef.current?.click()
  }

  async function runImport(file: File) {
    const target = importTarget.current
    if (target === null) return
    const dismiss = notify({ tone: 'neutral', text: t('settings.calendar.importing'), persistent: true })
    try {
      const result = await importCalendar(ownerOf(target.source), target.calendar.id, file)
      dismiss()
      if (result.failed.length === 0) {
        notify({ tone: 'success', text: t('settings.calendar.imported', { count: result.added + result.updated }) })
      } else {
        setImportResult(result)
      }
      eventsChanged()
    } catch (err) {
      dismiss()
      notify({ tone: 'danger', text: calendarErrorMessage(err) })
    }
  }

  async function runExport({ source, calendar }: Target) {
    try {
      await downloadAuthorizedFile(calendarExportUrl(ownerOf(source), calendar.id), `${calendar.name}.ics`)
    } catch (err) {
      notify({ tone: 'danger', text: calendarErrorMessage(err) })
    }
  }

  const rowActions = (source: CalendarSource): CalendarRowActions => ({
    onEdit: (calendar, focus) => setEditing({ sourceId: source.id, owner: ownerOf(source), calendar, focus }),
    onDelete: (calendar) => setDeleting({ source, calendar }),
    onImport: (calendar) => chooseImport({ source, calendar }),
    onExport: (calendar) => void runExport({ source, calendar }),
  })
  const onAdd = (source: CalendarSource) => setEditing({ sourceId: source.id, owner: ownerOf(source), calendar: null, focus: 'name' })

  const linkLimit = links.length >= MOST_LINKS ? t('settings.calendar.tooManyLinks') : undefined
  const subscriptionLimit = subscriptions.length >= MOST_SUBSCRIPTIONS ? t('settings.calendar.tooManySubscriptions') : undefined

  return (
    <div className="flex max-w-2xl flex-col gap-6">
      <h2 className="text-lg font-semibold">{t('settings.section.calendar')}</h2>
      <PreferenceChoiceGroup field="calendarWeekStart" label={t('settings.calendar.weekStart.label')} choices={WEEK_STARTS} />

      {accounts.length === 0 && (
        <div className="flex flex-col gap-1 border-t pt-6" aria-busy="true">
          <Skeleton className="h-11 rounded-lg" />
          <Skeleton className="h-11 rounded-lg" />
        </div>
      )}
      {accounts.map((source) => (
        <AccountBlock key={source.id} source={source} onAdd={() => onAdd(source)} actions={rowActions(source)} />
      ))}
      {links.map((source) => (
        <LinkBlock
          key={source.id}
          source={source}
          onAdd={() => onAdd(source)}
          actions={rowActions(source)}
          onEnterPassword={() => setPasswordFor(source.link)}
          onRemove={() => setRemoving(source)}
        />
      ))}
      {subscriptions.length > 0 && (
        <SubscriptionsBlock
          subscriptions={subscriptions}
          onEdit={(subscription) => setSubscribing({ subscription })}
          onRemove={(source) => setRemoving(source)}
        />
      )}

      <div className="flex flex-wrap gap-2 border-t pt-6">
        <UnavailableIf reason={linkLimit}>
          <Button type="button" variant="ghost" disabled={!extrasLoaded} onClick={() => setLinking(true)}>
            {t('settings.calendar.linkEllipsis')}
          </Button>
        </UnavailableIf>
        <UnavailableIf reason={subscriptionLimit}>
          <Button type="button" variant="ghost" disabled={!extrasLoaded} onClick={() => setSubscribing({ subscription: null })}>
            {t('settings.calendar.subscribeEllipsis')}
          </Button>
        </UnavailableIf>
      </div>

      <input
        ref={fileRef}
        type="file"
        accept=".ics,text/calendar"
        hidden
        onChange={(event) => {
          const file = event.target.files?.[0]
          // Cleared, so choosing the same file again imports it again.
          event.target.value = ''
          if (file !== undefined) void runImport(file)
        }}
      />

      {editing !== null && (
        <CalendarDialog
          editing={editing}
          onClose={() => setEditing(null)}
          onSaved={(saved) => {
            const { sourceId, calendar } = editing
            setEditing(null)
            updateCalendars(sourceId, (calendars) =>
              calendar === null ? [...calendars, saved] : calendars.map((entry) => (entry.id === saved.id ? saved : entry)),
            )
          }}
        />
      )}
      {linking && (
        <LinkDialog
          onClose={() => setLinking(false)}
          onLinked={(link) => {
            setLinking(false)
            linkSaved(link)
          }}
        />
      )}
      {passwordFor !== null && (
        <PasswordDialog
          link={passwordFor}
          onClose={() => setPasswordFor(null)}
          onSaved={(link) => {
            setPasswordFor(null)
            linkSaved(link)
          }}
        />
      )}
      {subscribing !== null && (
        <SubscriptionDialog
          subscription={subscribing.subscription}
          onClose={() => setSubscribing(null)}
          onSaved={(subscription) => {
            setSubscribing(null)
            subscriptionSaved(subscription)
            eventsChanged()
          }}
        />
      )}
      {importResult !== null && <ImportResultDialog result={importResult} onClose={() => setImportResult(null)} />}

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

      <AlertDialog
        open={removing !== null}
        onOpenChange={(open) => {
          if (!open) setRemoving(null)
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle className="wrap-break-word">
              {t('settings.calendar.removeConfirm', { name: removing?.name ?? '' })}
            </AlertDialogTitle>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction variant="destructive" onClick={() => void confirmRemove()}>
              {t('settings.calendar.remove')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
}

interface CalendarRowActions {
  onEdit: (calendar: Calendar, focus: 'name' | 'color') => void
  onDelete: (calendar: Calendar) => void
  onImport: (calendar: Calendar) => void
  onExport: (calendar: Calendar) => void
}

/** A source's calendars, with Add calendar… under them; mail accounts and linked accounts alike. */
function CalendarList({ source, onAdd, actions }: { source: CalendarSource; onAdd: () => void; actions: CalendarRowActions }) {
  const t = useT()
  const { preferences, setPreference } = usePreferences()
  const { id, calendars } = source
  const target = defaultCalendar(calendars, calendarDefaultOf(preferences, id))
  const hidden = calendarHiddenOf(preferences, id)
  const writableCount = calendars.filter((calendar) => !calendar.readOnly).length
  const managed = source.managed === 'google' ? t('settings.calendar.managedAtGoogle') : undefined

  function setShown(calendar: Calendar, shown: boolean) {
    const next = shown ? hidden.filter((entry) => entry !== calendar.id) : [...hidden, calendar.id]
    setPreference(calendarHiddenKey(id), next.length === 0 ? null : next)
  }

  return (
    <>
      <ul className="flex flex-col">
        {calendars.map((calendar) => (
          <CalendarRow
            key={calendar.id}
            calendar={calendar}
            isDefault={calendar.id === target?.id}
            last={!calendar.readOnly && writableCount === 1}
            managed={managed}
            shown={!hidden.includes(calendar.id)}
            onShownChange={(shown) => setShown(calendar, shown)}
            onEdit={(focus) => actions.onEdit(calendar, focus)}
            onMakeDefault={() => setPreference(calendarDefaultKey(id), calendar.id)}
            onDelete={() => actions.onDelete(calendar)}
            onImport={() => actions.onImport(calendar)}
            onExport={() => actions.onExport(calendar)}
          />
        ))}
      </ul>
      <UnavailableIf reason={managed}>
        <Button type="button" variant="ghost" className="self-start" onClick={onAdd}>
          {t('settings.calendar.add')}
        </Button>
      </UnavailableIf>
    </>
  )
}

/** Loading rows, or a failure with Try again, for a source that has no calendars to draw yet. */
function SourcePending({ source }: { source: CalendarSource }) {
  const t = useT()
  const { retrySource } = useCalendar()
  if (source.status === 'error') {
    return (
      <p role="alert" className="flex flex-wrap items-center gap-x-2 text-sm text-muted-foreground">
        <span>{t('settings.calendar.loadFailed')}</span>
        <Button type="button" variant="link" size="sm" className="h-auto p-0" onClick={() => retrySource(source.id)}>
          {t('calendar.agenda.tryAgain')}
        </Button>
      </p>
    )
  }
  return (
    <div className="flex flex-col gap-1" aria-busy="true">
      <Skeleton className="h-11 rounded-lg" />
      <Skeleton className="h-11 rounded-lg" />
    </div>
  )
}

/** A source with nothing to list: a muted line, and Add calendar… disabled for the same reason. */
function NoCalendars({ reason }: { reason: string }) {
  const t = useT()
  return (
    <>
      <p className="text-sm text-muted-foreground">{reason}</p>
      <Unavailable reason={reason}>
        <Button type="button" variant="ghost" className="self-start">
          {t('settings.calendar.add')}
        </Button>
      </Unavailable>
    </>
  )
}

/** One mail account: its calendars, Add calendar… and phone sync, or why there are none. */
function AccountBlock({ source, onAdd, actions }: { source: CalendarSource; onAdd: () => void; actions: CalendarRowActions }) {
  const t = useT()
  const headingId = useId()

  let body
  if (source.status === 'unavailable' && source.reason === 'calendar_access_needed') {
    body = <AllowAccess accountId={source.id} />
  } else if (source.status === 'unavailable' && source.reason === 'provider_unsupported') {
    body = <NoCalendars reason={t('settings.calendar.microsoftUnsupported')} />
  } else if (source.status === 'unavailable') {
    body = <NoCalendars reason={t('calendar.sheet.unavailable')} />
  } else if (source.calendars.length === 0 && source.status !== 'ready') {
    body = <SourcePending source={source} />
  } else {
    body = (
      <>
        <CalendarList source={source} onAdd={onAdd} actions={actions} />
        {/* Google's calendars reach a phone through Google itself, and phoneSetup is false for them. */}
        {source.sync !== null && source.phoneSetup && <PhoneSync accountId={source.id} sync={source.sync} />}
      </>
    )
  }

  return (
    <section aria-labelledby={headingId} className="flex min-w-0 flex-col gap-3 border-t pt-6">
      <h3 id={headingId} className="truncate text-sm font-semibold" title={source.name}>
        {source.name}
      </h3>
      {body}
    </section>
  )
}

/** "Allow calendar access" for a Google account signed in before calendars were asked for: off to
 * Google, and back to this page. */
function AllowAccess({ accountId }: { accountId: string }) {
  const t = useT()
  const notify = useNotify()
  const [pending, setPending] = useState(false)

  async function allow() {
    setPending(true)
    try {
      window.location.assign(await requestCalendarAccess(accountId))
    } catch (err) {
      notify({ tone: 'danger', text: calendarErrorMessage(err) })
      setPending(false)
    }
  }

  return (
    <Button type="button" className="self-start" disabled={pending} onClick={() => void allow()}>
      {t('settings.calendar.allowAccess')}
    </Button>
  )
}

/** The host of a link's calendar address, shown under its heading. */
function hostOf(url: string): string {
  try {
    return new URL(url).host
  } catch (err) {
    console.warn('A linked calendar address is not a URL', err)
    return url
  }
}

/** One linked calendar account: its calendars as a mail account's, or the way to enter its password
 * again; Remove… in its menu. No phone sync: the phone links the same service itself. */
function LinkBlock({
  source,
  onAdd,
  actions,
  onEnterPassword,
  onRemove,
}: {
  source: CalendarSource
  onAdd: () => void
  actions: CalendarRowActions
  onEnterPassword: () => void
  onRemove: () => void
}) {
  const t = useT()
  const headingId = useId()
  const groups: MenuAction[][] = [
    [{ id: 'remove', label: t('settings.calendar.removeEllipsis'), icon: <Trash2Icon />, destructive: true, run: onRemove }],
  ]

  let body
  if (source.reason === 'needs_password') {
    body = (
      <>
        <p className="text-sm text-destructive">{t('settings.calendar.needsPassword')}</p>
        <Button type="button" variant="outline" className="self-start" onClick={onEnterPassword}>
          <KeyRoundIcon />
          {t('settings.calendar.enterPassword')}
        </Button>
      </>
    )
  } else if (source.status === 'unavailable') {
    body = <NoCalendars reason={t('calendar.sheet.unavailable')} />
  } else if (source.calendars.length === 0 && source.status !== 'ready') {
    body = <SourcePending source={source} />
  } else {
    body = <CalendarList source={source} onAdd={onAdd} actions={actions} />
  }

  return (
    <section aria-labelledby={headingId} className="flex min-w-0 flex-col gap-3 border-t pt-6">
      <div className="flex min-w-0 items-center gap-3">
        <div className="flex min-w-0 flex-1 flex-col">
          <h3 id={headingId} className="truncate text-sm font-semibold" title={source.name}>
            {source.name}
          </h3>
          {source.link !== null && (
            <span dir="ltr" className="truncate text-xs text-muted-foreground">
              {hostOf(source.link.url)}
            </span>
          )}
        </div>
        <RowMenu label={source.name} groups={groups} />
      </div>
      {body}
    </section>
  )
}

/** The subscriptions: each a read-only calendar to show or hide, edit or remove. */
function SubscriptionsBlock({
  subscriptions,
  onEdit,
  onRemove,
}: {
  subscriptions: CalendarSource[]
  onEdit: (subscription: CalendarSubscription) => void
  onRemove: (source: CalendarSource) => void
}) {
  const t = useT()
  const headingId = useId()
  const { preferences, setPreference } = usePreferences()

  return (
    <section aria-labelledby={headingId} className="flex min-w-0 flex-col gap-3 border-t pt-6">
      <h3 id={headingId} className="text-sm font-semibold">
        {t('settings.calendar.subscriptions')}
      </h3>
      <ul className="flex flex-col">
        {subscriptions.map((source) => {
          const subscription = source.subscription
          if (subscription === null) return null
          // A subscription's one calendar is itself, so its own id is what hides it.
          const shown = !calendarHiddenOf(preferences, source.id).includes(source.id)
          const groups: MenuAction[][] = [
            [{ id: 'edit', label: t('settings.calendar.editEllipsis'), icon: <PencilIcon />, run: () => onEdit(subscription) }],
            [{ id: 'remove', label: t('settings.calendar.removeEllipsis'), icon: <Trash2Icon />, destructive: true, run: () => onRemove(source) }],
          ]
          return (
            <ActionMenu key={source.id} groups={groups}>
              <li className="flex min-h-11 min-w-0 items-center gap-3">
                <span aria-hidden="true" className="size-3 shrink-0 rounded-full" style={{ backgroundColor: eventColour(subscription.color) }} />
                <span className="flex min-w-0 flex-1 items-baseline gap-2">
                  <span dir="auto" className="truncate text-sm" title={subscription.name}>
                    {subscription.name}
                  </span>
                  {subscription.stale && <span className="shrink-0 text-xs text-muted-foreground">{t('settings.calendar.outOfDate')}</span>}
                </span>
                <Switch
                  aria-label={t('settings.calendar.show', { name: subscription.name })}
                  checked={shown}
                  onCheckedChange={(checked) => setPreference(calendarHiddenKey(source.id), checked ? null : [source.id])}
                />
                <RowMenu label={subscription.name} groups={groups} />
              </li>
            </ActionMenu>
          )
        })}
      </ul>
    </section>
  )
}

function CalendarRow({
  calendar,
  isDefault,
  last,
  managed,
  shown,
  onShownChange,
  onEdit,
  onMakeDefault,
  onDelete,
  onImport,
  onExport,
}: {
  calendar: Calendar
  isDefault: boolean
  /** The source's only writable calendar, which can't be deleted. */
  last: boolean
  /** Why the calendar itself can't be changed here (Google keeps it), or undefined. */
  managed: string | undefined
  shown: boolean
  onShownChange: (shown: boolean) => void
  onEdit: (focus: 'name' | 'color') => void
  onMakeDefault: () => void
  onDelete: () => void
  onImport: () => void
  onExport: () => void
}) {
  const t = useT()
  const readOnly = calendar.readOnly ? t('settings.calendar.readOnly') : undefined
  const unchangeable = readOnly ?? managed
  const groups: MenuAction[][] = [
    [
      { id: 'rename', label: t('settings.calendar.rename'), icon: <PencilIcon />, run: () => onEdit('name'), unavailableReason: unchangeable },
      { id: 'colour', label: t('settings.calendar.colour'), icon: <PaletteIcon />, run: () => onEdit('color'), unavailableReason: unchangeable },
      ...(isDefault
        ? []
        : [{ id: 'default', label: t('settings.calendar.makeDefault'), icon: <StarIcon />, run: onMakeDefault, unavailableReason: readOnly }]),
    ],
    [
      { id: 'import', label: t('settings.calendar.import'), icon: <UploadIcon />, run: onImport, unavailableReason: readOnly },
      { id: 'export', label: t('settings.calendar.export'), icon: <DownloadIcon />, run: onExport },
    ],
    [
      {
        id: 'delete',
        label: t('settings.shared.deleteEllipsis'),
        icon: <Trash2Icon />,
        destructive: true,
        run: onDelete,
        unavailableReason: unchangeable ?? (last ? t('settings.calendar.lastCalendar') : undefined),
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

/** How long before a setup link lapses that a fresh one is asked for, so the code on screen still
 * works when it is scanned. */
const RENEW_BEFORE = 60_000
/** The shortest wait before asking again, so a server clock that disagrees with this one can't make
 * the page ask over and over. */
const SHORTEST_RENEWAL = 10_000

/** What a phone needs to sync with a mail account: the setup link as a QR code to scan, Download for
 * the device the page is on, and the address and user name to set it up by hand. */
function PhoneSync({ accountId, sync }: { accountId: string; sync: CalendarSync }) {
  const t = useT()
  const notify = useNotify()
  const captionId = useId()
  const [link, setLink] = useState<CalendarPhoneLink | null>(null)
  const [failure, setFailure] = useState<string | null>(null)
  // Bumped to ask for a link again: before the one shown lapses, or on Try again.
  const [round, setRound] = useState(0)
  const [downloading, setDownloading] = useState(false)
  // The bundled server's mailboxes give the phone an app password of its own, never the mailbox's.
  const [appPasswordRound, setAppPasswordRound] = useState(0)
  const appPasswords = useAppPasswordList(accountId, appPasswordRound)
  const [creatingAppPassword, setCreatingAppPassword] = useState(false)

  useEffect(() => {
    let live = true
    let renew: ReturnType<typeof setTimeout> | undefined
    requestPhoneLink(accountId).then(
      (next) => {
        if (!live) return
        setLink(next)
        setFailure(null)
        const wait = Math.max(Date.parse(next.expiresAt) - Date.now() - RENEW_BEFORE, SHORTEST_RENEWAL)
        renew = setTimeout(() => setRound((value) => value + 1), wait)
      },
      (err: unknown) => {
        if (!live) return
        // The code shown would lapse soon, so it goes rather than staying up to fail on the phone.
        setLink(null)
        setFailure(calendarErrorMessage(err))
      },
    )
    return () => {
      live = false
      clearTimeout(renew)
    }
  }, [accountId, round])

  function retry() {
    setFailure(null)
    setRound((value) => value + 1)
  }

  // A fresh link each time, so one that lapsed while the page stood open never fails. The server
  // answers each device with what it installs, so the browser just goes there.
  async function download() {
    setDownloading(true)
    try {
      const fresh = await requestPhoneLink(accountId)
      window.location.assign(fresh.url)
    } catch (err) {
      notify({ tone: 'danger', text: calendarErrorMessage(err) })
    } finally {
      setDownloading(false)
    }
  }

  let code
  if (failure !== null) {
    code = (
      <p role="alert" className="flex flex-wrap items-center gap-x-2 text-sm text-muted-foreground">
        <span>{failure}</span>
        <Button type="button" variant="link" size="sm" className="h-auto p-0" onClick={retry}>
          {t('calendar.agenda.tryAgain')}
        </Button>
      </p>
    )
  } else if (link === null) {
    code = <Skeleton aria-busy="true" className="size-40 shrink-0 rounded-md" />
  } else {
    code = <QrCode text={link.url} labelledBy={captionId} />
  }

  return (
    <div className="flex flex-col gap-3 pt-2">
      <span className="text-sm font-medium">{t('settings.calendar.phone')}</span>
      <div className="flex flex-col items-start gap-4 sm:flex-row sm:items-center">
        {code}
        <div className="flex flex-col items-start gap-3">
          <p id={captionId} className="text-sm text-muted-foreground">
            {t('settings.calendar.phoneScan')}
          </p>
          <Button type="button" variant="outline" disabled={downloading} onClick={() => void download()}>
            <DownloadIcon />
            {t('settings.calendar.phoneDownload')}
          </Button>
          {appPasswords?.appPasswords === true && (
            <Button type="button" variant="outline" onClick={() => setCreatingAppPassword(true)}>
              <KeyRoundIcon />
              {t('settings.calendar.createAppPassword')}
            </Button>
          )}
        </div>
      </div>
      {appPasswords?.appPasswords === true && (
        <CreateAppPasswordDialog
          open={creatingAppPassword}
          onOpenChange={setCreatingAppPassword}
          accountId={accountId}
          scope="calendar"
          taken={appPasswords.items.map((item) => item.name)}
          onCreated={() => setAppPasswordRound((value) => value + 1)}
        />
      )}
      <Collapsible>
        <CollapsibleTrigger
          render={
            <Button
              type="button"
              variant="ghost"
              size="sm"
              className="-ms-2 text-muted-foreground [&[data-panel-open]>svg]:rotate-90 rtl:[&[data-panel-open]>svg]:-rotate-90"
            />
          }
        >
          <ChevronRightIcon className="transition-transform duration-(--motion-fast) ease-motion rtl:-scale-x-100" />
          {t('settings.calendar.setUpManually')}
        </CollapsibleTrigger>
        <CollapsibleContent className="flex flex-col gap-2 pt-2">
          <CopyRow label={t('settings.calendar.address')} copyLabel={t('settings.shared.copyAddress')} value={sync.url} />
          <CopyRow label={t('settings.calendar.username')} copyLabel={t('settings.calendar.copyUsername')} value={sync.username} />
          <div className="flex min-h-9 flex-col gap-0.5 sm:flex-row sm:items-center sm:gap-3">
            <span className="text-sm text-muted-foreground sm:w-24 sm:shrink-0">{t('settings.calendar.password')}</span>
            <span className="text-sm text-muted-foreground">
              {appPasswords?.appPasswords === true ? t('settings.calendar.appPassword') : t('settings.calendar.mailPassword')}
            </span>
          </div>
          <ol className="flex list-decimal flex-col gap-1 ps-5 pt-2 text-sm">
            <li>{t('settings.calendar.phoneStepApple')}</li>
            <li>{t('settings.calendar.phoneStepAndroid')}</li>
            <li>{t('settings.calendar.phoneStepEnter')}</li>
          </ol>
        </CollapsibleContent>
      </Collapsible>
    </div>
  )
}

const QUIET = 2

/** A QR code drawn in the text colour on the page's own background, so it scans in both themes. */
function QrCode({ text, labelledBy }: { text: string; labelledBy: string }) {
  const code = useMemo(() => {
    const { size, data } = QRCode.create(text).modules
    let path = ''
    for (let y = 0; y < size; y++) {
      for (let x = 0; x < size; x++) {
        if (data[y * size + x]) path += `M${x} ${y}h1v1h-1z`
      }
    }
    return { path, size }
  }, [text])
  // Two modules of quiet zone around it, which scanners need to find the code.
  const view = `-${QUIET} -${QUIET} ${code.size + 2 * QUIET} ${code.size + 2 * QUIET}`
  return (
    <svg role="img" aria-labelledby={labelledBy} viewBox={view} shapeRendering="crispEdges" className="size-40 shrink-0">
      <path d={code.path} fill="currentColor" />
    </svg>
  )
}

function CopyRow({ label, copyLabel, value }: { label: string; copyLabel: string; value: string }) {
  const copy = useCopyText()
  // Shown as text, not a field: the address comes from the mail server and isn't the person's to change.
  return (
    <div className="flex flex-col gap-0.5 sm:flex-row sm:items-center sm:gap-3">
      <span className="text-sm text-muted-foreground sm:w-24 sm:shrink-0">{label}</span>
      <div className="flex min-w-0 flex-1 items-center gap-1">
        <span dir="ltr" className="min-w-0 flex-1 text-sm break-all select-all">
          {value}
        </span>
        <Button type="button" variant="ghost" size="icon" aria-label={copyLabel} className="shrink-0" onClick={() => void copy(value)}>
          <CopyIcon />
        </Button>
      </div>
    </div>
  )
}
