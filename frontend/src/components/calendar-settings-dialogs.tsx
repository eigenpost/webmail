/**
 * The dialogs of Settings → Calendar: a calendar's name and colour, linking a calendar account and
 * entering its password again, subscribing to a calendar link, and an import's result when some
 * events didn't go in.
 */
import { useId, useState, type FormEvent, type ReactNode } from 'react'
import { LoaderCircleIcon } from 'lucide-react'
import type {
  Calendar,
  CalendarImportResult,
  CalendarLink,
  CalendarSubscription,
  EventColor,
} from '@eigenpost/api/types'
import type { CalendarOwner } from '@eigenpost/api'
import { Button } from '@eigenpost/ui/components/button'
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@eigenpost/ui/components/dialog'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Notice } from '@eigenpost/ui/components/notice'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { SWATCHES } from '@/components/calendar/colours'
import { useOfflineReason } from '@/context/connection-context'
import { useT, type TranslationKey } from '@/i18n'
import {
  ApiError,
  createCalendar,
  createCalendarLink,
  createCalendarSubscription,
  updateCalendar,
  updateCalendarLinkPassword,
  updateCalendarSubscription,
} from '@/lib/api'
import { calendarErrorMessage } from '@/lib/calendar-errors'

/** The contract's longest calendar or subscription name. */
const NAME_MAX = 100

function TextField({
  id,
  label,
  error,
  children,
}: {
  id: string
  label: string
  error: string | undefined
  children: ReactNode
}) {
  return (
    <div className="flex flex-col gap-1.5">
      <Label htmlFor={id}>{label}</Label>
      {children}
      {error !== undefined && (
        <p id={`${id}-error`} className="text-sm text-destructive">
          {error}
        </p>
      )}
    </div>
  )
}

/** The props a field takes to show its error. */
function invalid(id: string, error: string | undefined) {
  return {
    'aria-invalid': error !== undefined || undefined,
    'aria-describedby': error !== undefined ? `${id}-error` : undefined,
  }
}

/** The eight colours as radios, the editor's swatches. */
function ColourField({
  name,
  value,
  autoFocus,
  disabled,
  error,
  onChange,
}: {
  name: string
  value: EventColor
  autoFocus: boolean
  disabled: boolean
  error: string | undefined
  onChange: (color: EventColor) => void
}) {
  const t = useT()
  return (
    <fieldset disabled={disabled} className="flex flex-col gap-1.5">
      <legend className="mb-1.5 text-sm font-medium">{t('calendar.editor.colour')}</legend>
      <div className="flex flex-wrap gap-2">
        {SWATCHES.map((swatch) => (
          <label
            key={swatch.name}
            className="relative flex size-7 cursor-pointer items-center justify-center rounded-full ring-offset-2 ring-offset-popover has-checked:ring-2 has-checked:ring-foreground has-focus-visible:ring-2 has-focus-visible:ring-ring has-disabled:cursor-default pointer-coarse:size-11"
          >
            <input
              type="radio"
              name={name}
              value={swatch.name}
              checked={value === swatch.name}
              autoFocus={autoFocus && value === swatch.name}
              onChange={() => onChange(swatch.name)}
              className="sr-only"
            />
            <span aria-hidden="true" className="size-6 rounded-full" style={{ backgroundColor: swatch.colour }} />
            <span className="sr-only">{t(swatch.label)}</span>
          </label>
        ))}
      </div>
      {error !== undefined && <p className="text-sm text-destructive">{error}</p>}
    </fieldset>
  )
}

/** Cancel and the submit button; the submit shows a spinner while the server checks. */
function Footer({ formId, pending, label, onCancel }: { formId: string; pending: boolean; label: string; onCancel: () => void }) {
  const t = useT()
  const offlineReason = useOfflineReason()
  return (
    <DialogFooter>
      <Button type="button" variant="outline" disabled={pending} onClick={onCancel}>
        {t('common.cancel')}
      </Button>
      <UnavailableIf reason={offlineReason}>
        <Button type="submit" form={formId} disabled={pending} aria-busy={pending || undefined}>
          {pending && <LoaderCircleIcon className="animate-spin" aria-hidden="true" />}
          {label}
        </Button>
      </UnavailableIf>
    </DialogFooter>
  )
}

/** What the calendar dialog edits: a new calendar of a source, or one of its calendars. */
export type CalendarEditing = { sourceId: string; owner: CalendarOwner; calendar: Calendar | null; focus: 'name' | 'color' }

/** Add, rename or recolour one calendar: its name and one of the eight colours. */
export function CalendarDialog({
  editing,
  onClose,
  onSaved,
}: {
  editing: CalendarEditing
  onClose: () => void
  onSaved: (calendar: Calendar) => void
}) {
  const t = useT()
  const formId = useId()
  const { owner, calendar, focus } = editing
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
        onSaved(await createCalendar(owner, { name: trimmed, color }))
        return
      }
      // Only what changed, so a calendar with no colour keeps none when only renamed.
      const changes = {
        ...(trimmed !== calendar.name ? { name: trimmed } : {}),
        ...(color !== (calendar.color ?? 'blue') ? { color } : {}),
      }
      onSaved(Object.keys(changes).length === 0 ? calendar : await updateCalendar(owner, calendar.id, changes))
    } catch (err) {
      if (err instanceof ApiError && err.code === 'invalid_request' && (err.field === 'name' || err.field === 'color')) {
        setFieldErrors({ [err.field]: err.message })
      } else {
        setError(calendarErrorMessage(err))
      }
    } finally {
      setPending(false)
    }
  }

  const nameId = `${formId}-name`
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
          <TextField id={nameId} label={t('settings.calendar.name')} error={fieldErrors.name}>
            <Input
              id={nameId}
              dir="auto"
              required
              maxLength={NAME_MAX}
              autoFocus={focus === 'name'}
              value={name}
              disabled={pending}
              {...invalid(nameId, fieldErrors.name)}
              onChange={(event) => setName(event.target.value)}
            />
          </TextField>
          <ColourField
            name={`${formId}-color`}
            value={color}
            autoFocus={focus === 'color'}
            disabled={pending}
            error={fieldErrors.color}
            onChange={setColor}
          />
        </form>
        {error !== null && <Notice tone="danger">{error}</Notice>}
        <Footer formId={formId} pending={pending} label={pending ? t('settings.shared.saving') : t('common.save')} onCancel={onClose} />
      </DialogContent>
    </Dialog>
  )
}

type LinkField = 'address' | 'password' | 'url' | 'username'

/** Link a calendar account without mail: an address and a password, and the server address and
 * user name once the server couldn't be found or refused them. */
export function LinkDialog({ onClose, onLinked }: { onClose: () => void; onLinked: (link: CalendarLink) => void }) {
  const t = useT()
  const formId = useId()
  const [address, setAddress] = useState('')
  const [password, setPassword] = useState('')
  const [url, setUrl] = useState('')
  const [username, setUsername] = useState('')
  // The common case is two fields; the other two show once the server says they're needed.
  const [expanded, setExpanded] = useState(false)
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [fieldErrors, setFieldErrors] = useState<Partial<Record<LinkField, string>>>({})

  function expand() {
    if (expanded) return
    setExpanded(true)
    // Some servers (Nextcloud) sign in with a name that isn't the address; it starts as the address.
    setUsername(address.trim())
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (pending) return
    const trimmed = address.trim()
    const errors: Partial<Record<LinkField, string>> = {}
    if (trimmed === '') errors.address = t('calendar.error.required')
    if (password === '') errors.password = t('calendar.error.required')
    if (Object.keys(errors).length > 0) {
      setFieldErrors(errors)
      return
    }
    setPending(true)
    setError(null)
    setFieldErrors({})
    try {
      onLinked(
        await createCalendarLink({
          address: trimmed,
          password,
          username: expanded ? username.trim() : trimmed,
          url: expanded ? url.trim() : '',
        }),
      )
    } catch (err) {
      if (err instanceof ApiError && err.code === 'calendar_server_not_found') {
        expand()
        setFieldErrors({ url: err.message })
      } else if (err instanceof ApiError && err.code === 'sign_in_failed') {
        expand()
        setFieldErrors({ password: err.message })
      } else if (
        err instanceof ApiError &&
        err.code === 'invalid_request' &&
        (err.field === 'address' || err.field === 'password' || err.field === 'url' || err.field === 'username')
      ) {
        if (err.field === 'url' || err.field === 'username') expand()
        setFieldErrors({ [err.field]: err.message })
      } else {
        setError(calendarErrorMessage(err))
      }
    } finally {
      setPending(false)
    }
  }

  const id = (field: LinkField) => `${formId}-${field}`
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !pending) onClose()
      }}
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t('settings.calendar.linkTitle')}</DialogTitle>
        </DialogHeader>
        <form id={formId} className="flex flex-col gap-4" noValidate onSubmit={(event) => void submit(event)}>
          <TextField id={id('address')} label={t('settings.calendar.email')} error={fieldErrors.address}>
            <Input
              id={id('address')}
              type="email"
              dir="ltr"
              autoComplete="username"
              autoFocus
              required
              maxLength={320}
              value={address}
              readOnly={pending}
              {...invalid(id('address'), fieldErrors.address)}
              onChange={(event) => setAddress(event.target.value)}
            />
          </TextField>
          <TextField id={id('password')} label={t('settings.calendar.password')} error={fieldErrors.password}>
            <Input
              id={id('password')}
              type="password"
              autoComplete="current-password"
              required
              value={password}
              readOnly={pending}
              {...invalid(id('password'), fieldErrors.password)}
              onChange={(event) => setPassword(event.target.value)}
            />
          </TextField>
          {expanded && (
            <>
              <TextField id={id('url')} label={t('settings.calendar.serverAddress')} error={fieldErrors.url}>
                <Input
                  id={id('url')}
                  type="url"
                  dir="ltr"
                  inputMode="url"
                  autoComplete="url"
                  maxLength={2048}
                  value={url}
                  readOnly={pending}
                  {...invalid(id('url'), fieldErrors.url)}
                  onChange={(event) => setUrl(event.target.value)}
                />
              </TextField>
              <TextField id={id('username')} label={t('settings.calendar.username')} error={fieldErrors.username}>
                <Input
                  id={id('username')}
                  dir="ltr"
                  autoComplete="off"
                  maxLength={320}
                  value={username}
                  readOnly={pending}
                  {...invalid(id('username'), fieldErrors.username)}
                  onChange={(event) => setUsername(event.target.value)}
                />
              </TextField>
            </>
          )}
        </form>
        {error !== null && <Notice tone="danger">{error}</Notice>}
        <Footer formId={formId} pending={pending} label={t('settings.calendar.link')} onCancel={onClose} />
      </DialogContent>
    </Dialog>
  )
}

/** A linked account's new password, after the stored one stopped working. */
export function PasswordDialog({
  link,
  onClose,
  onSaved,
}: {
  link: CalendarLink
  onClose: () => void
  onSaved: (link: CalendarLink) => void
}) {
  const t = useT()
  const formId = useId()
  const [password, setPassword] = useState('')
  const [pending, setPending] = useState(false)
  const [fieldError, setFieldError] = useState<string | undefined>(undefined)
  const [error, setError] = useState<string | null>(null)

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (pending) return
    if (password === '') {
      setFieldError(t('calendar.error.required'))
      return
    }
    setPending(true)
    setError(null)
    setFieldError(undefined)
    try {
      onSaved(await updateCalendarLinkPassword(link.id, password))
    } catch (err) {
      if (err instanceof ApiError && (err.code === 'sign_in_failed' || (err.code === 'invalid_request' && err.field === 'password'))) {
        setFieldError(err.message)
      } else {
        setError(calendarErrorMessage(err))
      }
    } finally {
      setPending(false)
    }
  }

  const passwordId = `${formId}-password`
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !pending) onClose()
      }}
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t('settings.calendar.enterPassword')}</DialogTitle>
        </DialogHeader>
        <form id={formId} className="flex flex-col gap-4" noValidate onSubmit={(event) => void submit(event)}>
          {/* For the password manager, which fills by the user name next to the password. */}
          <input type="text" hidden readOnly autoComplete="username" value={link.username} />
          <p dir="ltr" className="truncate text-sm" title={link.address}>
            {link.address}
          </p>
          <TextField id={passwordId} label={t('settings.calendar.password')} error={fieldError}>
            <Input
              id={passwordId}
              type="password"
              autoComplete="current-password"
              autoFocus
              required
              value={password}
              readOnly={pending}
              {...invalid(passwordId, fieldError)}
              onChange={(event) => setPassword(event.target.value)}
            />
          </TextField>
        </form>
        {error !== null && <Notice tone="danger">{error}</Notice>}
        <Footer formId={formId} pending={pending} label={t('common.save')} onCancel={onClose} />
      </DialogContent>
    </Dialog>
  )
}

type SubscriptionField = 'url' | 'name' | 'color'

/** Subscribe to a calendar link, or rename and recolour a subscription (its link stays). */
export function SubscriptionDialog({
  subscription,
  onClose,
  onSaved,
}: {
  subscription: CalendarSubscription | null
  onClose: () => void
  onSaved: (subscription: CalendarSubscription) => void
}) {
  const t = useT()
  const formId = useId()
  const [url, setUrl] = useState(subscription?.url ?? '')
  const [name, setName] = useState(subscription?.name ?? '')
  const [color, setColor] = useState<EventColor>(subscription?.color ?? 'blue')
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [fieldErrors, setFieldErrors] = useState<Partial<Record<SubscriptionField, string>>>({})

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (pending) return
    const trimmedUrl = url.trim()
    const trimmedName = name.trim()
    const errors: Partial<Record<SubscriptionField, string>> = {}
    if (trimmedUrl === '') errors.url = t('calendar.error.required')
    if (trimmedName === '') errors.name = t('calendar.error.required')
    if (Object.keys(errors).length > 0) {
      setFieldErrors(errors)
      return
    }
    setPending(true)
    setError(null)
    setFieldErrors({})
    try {
      if (subscription === null) {
        onSaved(await createCalendarSubscription({ url: trimmedUrl, name: trimmedName, color }))
        return
      }
      const changes = {
        ...(trimmedName !== subscription.name ? { name: trimmedName } : {}),
        ...(color !== (subscription.color ?? 'blue') ? { color } : {}),
      }
      onSaved(Object.keys(changes).length === 0 ? subscription : await updateCalendarSubscription(subscription.id, changes))
    } catch (err) {
      if (err instanceof ApiError && err.code === 'invalid_request' && (err.field === 'name' || err.field === 'color' || err.field === 'url')) {
        setFieldErrors({ [err.field]: err.message })
      } else if (
        err instanceof ApiError &&
        (err.code === 'feed_unreachable' || err.code === 'not_a_calendar' || err.code === 'subscription_exists')
      ) {
        // What's wrong is the link.
        setFieldErrors({ url: err.message })
      } else {
        setError(calendarErrorMessage(err))
      }
    } finally {
      setPending(false)
    }
  }

  const urlId = `${formId}-url`
  const nameId = `${formId}-name`
  const editing = subscription !== null
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !pending) onClose()
      }}
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{editing ? t('settings.calendar.editSubscriptionTitle') : t('settings.calendar.subscribeTitle')}</DialogTitle>
        </DialogHeader>
        <form id={formId} className="flex flex-col gap-4" noValidate onSubmit={(event) => void submit(event)}>
          <TextField id={urlId} label={t('settings.calendar.feedUrl')} error={fieldErrors.url}>
            <Input
              id={urlId}
              type="url"
              dir="ltr"
              inputMode="url"
              autoFocus={!editing}
              required
              maxLength={2048}
              value={url}
              readOnly={editing || pending}
              {...invalid(urlId, fieldErrors.url)}
              onChange={(event) => setUrl(event.target.value)}
            />
          </TextField>
          <TextField id={nameId} label={t('settings.calendar.name')} error={fieldErrors.name}>
            <Input
              id={nameId}
              dir="auto"
              required
              maxLength={NAME_MAX}
              autoFocus={editing}
              value={name}
              readOnly={pending}
              {...invalid(nameId, fieldErrors.name)}
              onChange={(event) => setName(event.target.value)}
            />
          </TextField>
          <ColourField
            name={`${formId}-color`}
            value={color}
            autoFocus={false}
            disabled={pending}
            error={fieldErrors.color}
            onChange={setColor}
          />
        </form>
        {error !== null && <Notice tone="danger">{error}</Notice>}
        <Footer
          formId={formId}
          pending={pending}
          label={editing ? t('common.save') : t('settings.calendar.subscribe')}
          onCancel={onClose}
        />
      </DialogContent>
    </Dialog>
  )
}

/** Why an event didn't go in; a reason this app doesn't know yet reads as refused. */
function failureReason(reason: string): TranslationKey {
  if (reason === 'not_an_event') return 'settings.calendar.importFailed.notAnEvent'
  if (reason === 'invalid') return 'settings.calendar.importFailed.invalid'
  return 'settings.calendar.importFailed.refused'
}

/** An import that left some events out: how many went in, and each one that didn't, with why. */
export function ImportResultDialog({ result, onClose }: { result: CalendarImportResult; onClose: () => void }) {
  const t = useT()
  const done = result.added + result.updated
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose()
      }}
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t('settings.calendar.importedSome', { done, total: done + result.failed.length })}</DialogTitle>
        </DialogHeader>
        <ul className="-mx-4 flex max-h-72 flex-col gap-2 overflow-y-auto px-4 text-sm">
          {result.failed.map((failure, index) => (
            <li key={`${failure.uid}-${index}`} className="flex min-w-0 flex-col">
              <span dir="auto" className="wrap-break-word">
                {failure.title || failure.uid}
              </span>
              <span className="text-muted-foreground">{t(failureReason(failure.reason))}</span>
            </li>
          ))}
        </ul>
        <DialogFooter>
          <Button type="button" onClick={onClose}>
            {t('common.close')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
