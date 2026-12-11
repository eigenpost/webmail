/**
 * Settings → Calendar: each mail account's and each linked calendar account's calendars (show or
 * hide, the default new events go to, add, rename, recolour, delete, import, export), what a phone
 * needs to sync with a mail account, and the subscriptions to calendar links. The day weeks start on
 * is on General.
 *
 * The calendars are the ones the calendar provider already loaded; a change made here goes into
 * that list at once, so the sheet and the page draw it without asking the server again.
 */
import { Fragment, useEffect, useId, useRef, useState, type ReactNode } from 'react'
import {
  ChevronRightIcon,
  CopyIcon,
  DownloadIcon,
  KeyRoundIcon,
  MoreHorizontalIcon,
  PaletteIcon,
  PencilIcon,
  SmartphoneIcon,
  StarIcon,
  Trash2Icon,
  UploadIcon,
} from 'lucide-react'
import { useProviderReturn } from '@/hooks/use-provider-return'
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
import { UnavailableIf, UnavailableMenuItem } from '@eigenpost/ui/components/unavailable'
import { useCopyText } from '@eigenpost/ui/hooks/use-copy-text'
import { useTouch } from '@eigenpost/ui/hooks/use-touch'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { cn } from '@eigenpost/ui/lib/utils'
import { ActionMenu, type MenuAction } from '@/components/action-menu'
import { AddDeviceDialog } from '@/components/add-device'
import { CreateAppPasswordDialog } from '@/components/app-passwords'
import { QrCode } from '@/components/qr-code'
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
import { ROW, ROWS, SettingsGroup, SettingsPage } from '@/components/settings/rows'
import { ownerOf, useCalendar, type CalendarSource } from '@/context/calendar-context'
import { usePreferences } from '@/context/preferences-context'
import { useT } from '@/i18n'
import { useAppPasswordList } from '@/hooks/use-app-password-list'
import { useOpenPhoneLink } from '@/hooks/use-phone-link'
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
import { calendarDefaultKey, calendarDefaultOf, calendarHiddenKey, calendarHiddenOf } from '@/lib/preferences'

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
    <SettingsPage
      title={t('settings.section.calendar')}
      actions={
        <div className="flex flex-wrap gap-2">
          <UnavailableIf reason={linkLimit}>
            <Button type="button" variant="outline" size="sm" disabled={!extrasLoaded} onClick={() => setLinking(true)}>
              {t('settings.calendar.linkEllipsis')}
            </Button>
          </UnavailableIf>
          <UnavailableIf reason={subscriptionLimit}>
            <Button type="button" variant="outline" size="sm" disabled={!extrasLoaded} onClick={() => setSubscribing({ subscription: null })}>
              {t('settings.calendar.subscribeEllipsis')}
            </Button>
          </UnavailableIf>
        </div>
      }
    >
      {accounts.length === 0 && (
        <SettingsGroup>
          <PendingRows />
        </SettingsGroup>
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
    </SettingsPage>
  )
}

interface CalendarRowActions {
  onEdit: (calendar: Calendar, focus: 'name' | 'color') => void
  onDelete: (calendar: Calendar) => void
  onImport: (calendar: Calendar) => void
  onExport: (calendar: Calendar) => void
}

/** One source's group: its name (and a line under it), its actions beside, its rows on one surface. */
function SourceGroup({
  name,
  detail,
  actions,
  children,
}: {
  name: string
  detail?: ReactNode
  actions?: ReactNode
  children: ReactNode
}) {
  const headingId = useId()
  return (
    <section aria-labelledby={headingId} className="flex min-w-0 flex-col gap-2.5">
      <div className="flex min-h-7 items-center justify-between gap-2">
        <div className="flex min-w-0 flex-col">
          <h3 id={headingId} className="truncate text-sm font-semibold" title={name}>
            {name}
          </h3>
          {detail}
        </div>
        {actions !== undefined && <div className="flex shrink-0 items-center gap-1">{actions}</div>}
      </div>
      <div className={ROWS}>{children}</div>
    </section>
  )
}

/** Add calendar…, beside a source's name; disabled with the reason where the source can't take one. */
function AddCalendar({ reason, onAdd }: { reason: string | undefined; onAdd?: () => void }) {
  const t = useT()
  const button = (
    <Button type="button" variant="ghost" size="sm" onClick={onAdd}>
      {t('settings.calendar.add')}
    </Button>
  )
  return <UnavailableIf reason={reason}>{button}</UnavailableIf>
}

/** A source's calendars, one row each; mail accounts and linked accounts alike. */
function CalendarList({ source, actions }: { source: CalendarSource; actions: CalendarRowActions }) {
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
    <ul className="flex flex-col divide-y">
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
  )
}

/** Two rows standing in for calendars still loading. */
function PendingRows() {
  return (
    <div className="flex flex-col divide-y" aria-busy="true">
      <div className={ROW}>
        <Skeleton className="h-6 w-full" />
      </div>
      <div className={ROW}>
        <Skeleton className="h-6 w-full" />
      </div>
    </div>
  )
}

/** Loading rows, or a failure with Try again, for a source that has no calendars to draw yet. */
function SourcePending({ source }: { source: CalendarSource }) {
  const t = useT()
  const { retrySource } = useCalendar()
  if (source.status === 'error') {
    return (
      <p role="alert" className={cn(ROW, 'flex flex-wrap items-center justify-between gap-x-3 gap-y-2 text-sm text-destructive')}>
        <span>{t('settings.calendar.couldNotLoad')}</span>
        <Button type="button" variant="outline" size="sm" className="text-foreground pointer-coarse:h-11" onClick={() => retrySource(source.id)}>
          {t('calendar.agenda.tryAgain')}
        </Button>
      </p>
    )
  }
  return <PendingRows />
}

/** A source with nothing to list says why; its Add calendar… is disabled for the same reason. */
function NoCalendars({ reason }: { reason: string }) {
  return <p className={cn(ROW, 'text-sm text-muted-foreground')}>{reason}</p>
}

/** One mail account: its calendars and phone sync, or why there are none. */
function AccountBlock({ source, onAdd, actions }: { source: CalendarSource; onAdd: () => void; actions: CalendarRowActions }) {
  const t = useT()

  let body
  let add: ReactNode
  if (source.status === 'unavailable' && source.reason === 'calendar_access_needed') {
    body = <AllowAccess accountId={source.id} />
  } else if (source.status === 'unavailable' && source.reason === 'provider_unsupported') {
    const reason = t('settings.calendar.microsoftUnsupported')
    body = <NoCalendars reason={reason} />
    add = <AddCalendar reason={reason} />
  } else if (source.status === 'unavailable') {
    const reason = t('calendar.sheet.unavailable')
    body = <NoCalendars reason={reason} />
    add = <AddCalendar reason={reason} />
  } else if (source.calendars.length === 0 && source.status !== 'ready') {
    body = <SourcePending source={source} />
  } else {
    body = (
      <>
        <CalendarList source={source} actions={actions} />
        {/* Google's calendars reach a phone through Google itself, and phoneSetup is false for them. */}
        {source.sync !== null && source.phoneSetup && <PhoneSync accountId={source.id} sync={source.sync} />}
      </>
    )
    add = <AddCalendar reason={source.managed === 'google' ? t('settings.calendar.managedAtGoogle') : undefined} onAdd={onAdd} />
  }

  return (
    <SourceGroup name={source.name} actions={add}>
      {body}
    </SourceGroup>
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
    <div className={ROW}>
      <Button type="button" size="sm" disabled={pending} onClick={() => void allow()}>
        {t('settings.calendar.allowAccess')}
      </Button>
    </div>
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
  const groups: MenuAction[][] = [
    [{ id: 'remove', label: t('settings.calendar.removeEllipsis'), icon: <Trash2Icon />, destructive: true, run: onRemove }],
  ]

  let body
  let add: ReactNode = null
  if (source.reason === 'needs_password') {
    body = (
      <div className={cn(ROW, 'flex flex-wrap items-center justify-between gap-x-6 gap-y-2.5')}>
        <p className="text-sm text-destructive">{t('settings.calendar.needsPassword')}</p>
        <Button type="button" variant="outline" size="sm" onClick={onEnterPassword}>
          <KeyRoundIcon />
          {t('settings.calendar.enterPassword')}
        </Button>
      </div>
    )
  } else if (source.status === 'unavailable') {
    const reason = t('calendar.sheet.unavailable')
    body = <NoCalendars reason={reason} />
    add = <AddCalendar reason={reason} />
  } else if (source.calendars.length === 0 && source.status !== 'ready') {
    body = <SourcePending source={source} />
  } else {
    body = <CalendarList source={source} actions={actions} />
    add = <AddCalendar reason={source.managed === 'google' ? t('settings.calendar.managedAtGoogle') : undefined} onAdd={onAdd} />
  }

  return (
    <SourceGroup
      name={source.name}
      detail={
        source.link !== null && (
          <span dir="ltr" className="truncate text-xs text-muted-foreground">
            {hostOf(source.link.url)}
          </span>
        )
      }
      actions={
        <>
          {add}
          <RowMenu label={source.name} groups={groups} />
        </>
      }
    >
      {body}
    </SourceGroup>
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
  const { preferences, setPreference } = usePreferences()

  return (
    <SettingsGroup anchor="calendarSubscriptions" title={t('settings.calendar.subscriptions')}>
      <ul className="flex flex-col divide-y">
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
              <li className={cn(ROW, 'flex min-w-0 items-center gap-3')}>
                <span aria-hidden="true" className="size-3 shrink-0 rounded-full" style={{ backgroundColor: eventColour(subscription.color) }} />
                <span className="flex min-w-0 flex-1 items-baseline gap-2">
                  <span dir="auto" className="truncate text-sm font-medium" title={subscription.name}>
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
    </SettingsGroup>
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
      <li className={cn(ROW, 'flex min-w-0 items-center gap-3')}>
        <span aria-hidden="true" className="size-3 shrink-0 rounded-full" style={{ backgroundColor: eventColour(calendar.color) }} />
        <span className="flex min-w-0 flex-1 items-baseline gap-2">
          <span dir="auto" className="truncate text-sm font-medium" title={calendar.name}>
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

/** What a phone needs to sync with a mail account: Add a device where the mailbox has app passwords,
 * else the setup link as a QR code and Download; and the address and user name to set it up by hand. */
function PhoneSync({ accountId, sync }: { accountId: string; sync: CalendarSync }) {
  const t = useT()
  // The bundled server's mailboxes give the phone an app password of its own, never the mailbox's.
  const [appPasswordRound, setAppPasswordRound] = useState(0)
  const appPasswords = useAppPasswordList(accountId, appPasswordRound)
  const ownPasswords = appPasswords !== null && appPasswords !== 'failed' && appPasswords.appPasswords ? appPasswords : null
  const [creatingAppPassword, setCreatingAppPassword] = useState(false)
  const [addingDevice, setAddingDevice] = useState(false)
  const reload = () => setAppPasswordRound((value) => value + 1)

  let setup
  if (appPasswords === null) {
    setup = <Skeleton aria-busy="true" className="h-8 w-40 rounded-lg" />
  } else if (ownPasswords !== null) {
    setup = (
      <div className="flex flex-wrap gap-2">
        <Button type="button" size="sm" onClick={() => setAddingDevice(true)}>
          <SmartphoneIcon />
          {t('settings.devices.add')}
        </Button>
        <Button type="button" variant="outline" size="sm" onClick={() => setCreatingAppPassword(true)}>
          <KeyRoundIcon />
          {t('settings.calendar.createAppPassword')}
        </Button>
      </div>
    )
  } else {
    setup = <PhoneLinkSetup accountId={accountId} />
  }

  return (
    <div className={cn(ROW, 'flex flex-col gap-3')}>
      <span className="text-sm font-medium">{t('settings.calendar.phone')}</span>
      {setup}
      {ownPasswords !== null && (
        <>
          <AddDeviceDialog
            open={addingDevice}
            onOpenChange={(next) => {
              setAddingDevice(next)
              if (!next) reload()
            }}
            accountId={accountId}
            address={sync.username}
            scope="calendar"
            taken={ownPasswords.items.map((item) => item.name)}
            onCreated={reload}
          />
          <CreateAppPasswordDialog
            open={creatingAppPassword}
            onOpenChange={setCreatingAppPassword}
            accountId={accountId}
            scope="calendar"
            taken={ownPasswords.items.map((item) => item.name)}
            onCreated={reload}
          />
        </>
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
              {ownPasswords !== null ? t('settings.calendar.appPassword') : t('settings.calendar.mailPassword')}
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

/** The setup link as a QR code to scan, renewed before it lapses, and Download for the device the page is on. */
function PhoneLinkSetup({ accountId }: { accountId: string }) {
  const t = useT()
  const captionId = useId()
  const [link, setLink] = useState<CalendarPhoneLink | null>(null)
  const [failure, setFailure] = useState<string | null>(null)
  // Bumped to ask for a link again: before the one shown lapses, or on Try again.
  const [round, setRound] = useState(0)
  const download = useOpenPhoneLink(accountId)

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
    <div className="flex flex-col items-start gap-4 sm:flex-row sm:items-center">
      {code}
      <div className="flex flex-col items-start gap-3">
        <p id={captionId} className="text-sm text-muted-foreground">
          {t('settings.calendar.phoneScan')}
        </p>
        <Button type="button" variant="outline" size="sm" disabled={download.opening} onClick={() => void download.open()}>
          <DownloadIcon />
          {t('settings.calendar.phoneDownload')}
        </Button>
      </div>
    </div>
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
