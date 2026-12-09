/**
 * App passwords: one password per phone or mail app, for a mailbox on the bundled server, which
 * those apps can't sign in to with Eigenpost. Settings → Security lists and removes them; Create,
 * here and beside the calendar's QR code, asks the name (and what it is for), then verifies, then
 * shows the password once with what else the device asks for. Closing that view loses the password
 * for good: only its hash is kept.
 */
import { useCallback, useEffect, useId, useRef, useState, type FormEvent } from 'react'
import { CheckIcon, CopyIcon } from 'lucide-react'
import type { AppPassword, AppPasswordScope, AppPasswordServer, CreatedAppPassword } from '@eigenpost/api/types'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@eigenpost/ui/components/alert-dialog'
import { AnswerGroup } from '@eigenpost/ui/components/answer-group'
import { Button } from '@eigenpost/ui/components/button'
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@eigenpost/ui/components/dialog'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Notice } from '@eigenpost/ui/components/notice'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@eigenpost/ui/components/select'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { StatusBadge } from '@eigenpost/ui/components/status-badge'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { useCopyText } from '@eigenpost/ui/hooks/use-copy-text'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { formatFullDate, formatMessageDate } from '@eigenpost/i18n/format-date'
import { VerifySteps, type VerifiedStep } from '@/components/verify-dialog'
import { useOffline, useOfflineReason } from '@/context/connection-context'
import { useAccounts } from '@/hooks/use-accounts'
import { useClock } from '@/hooks/use-clock'
import { useSession } from '@/hooks/use-session'
import { accountAddress } from '@/lib/account-address'
import { ApiError, createAppPassword, listAppPasswords, removeAppPassword } from '@/lib/api'
import { t as translate, useT, type TranslationKey } from '@/i18n'

/** The longest name an app password takes. */
const NAME_MAX = 64

const SCOPE_LABEL: Record<AppPasswordScope, TranslationKey> = {
  mail: 'settings.appPasswords.scope.mail',
  calendar: 'settings.appPasswords.scope.calendar',
  both: 'settings.appPasswords.scope.both',
}

const SCOPES: AppPasswordScope[] = ['mail', 'calendar', 'both']

/** One account's app passwords as loaded: the list, the mailbox can't have them, or a failure. */
type Loaded =
  | { for: string; kind: 'list'; items: AppPassword[] }
  | { for: string; kind: 'unavailable' }
  | { for: string; kind: 'error'; message: string }

/** Settings → Security → App passwords, for one account at a time. */
export function AppPasswordsSection() {
  const t = useT()
  const id = useId()
  const { activeAccountId } = useSession()
  const { data: accounts } = useAccounts()
  const [pickedAccountId, setPickedAccountId] = useState<string | null>(null)
  const accountId =
    (pickedAccountId !== null && accounts?.some((a) => a.id === pickedAccountId) ? pickedAccountId : null) ??
    activeAccountId ??
    accounts?.find((a) => a.isPrimary)?.id ??
    accounts?.[0]?.id ??
    ''
  const offline = useOffline()
  const offlineReason = useOfflineReason()
  const [loaded, setLoaded] = useState<Loaded | null>(null)
  const [version, setVersion] = useState(0)
  const [creating, setCreating] = useState(false)
  // The one to remove stays set while its dialog animates closed, so the title keeps its name.
  const [removing, setRemoving] = useState<AppPassword | null>(null)
  const [confirming, setConfirming] = useState(false)
  const notify = useNotify()

  useEffect(() => {
    if (!accountId || offline) return
    let cancelled = false
    listAppPasswords(accountId)
      .then((list) => {
        if (cancelled) return
        setLoaded(list.appPasswords ? { for: accountId, kind: 'list', items: list.items } : { for: accountId, kind: 'unavailable' })
      })
      .catch((err: unknown) => {
        if (cancelled) return
        setLoaded({
          for: accountId,
          kind: 'error',
          message: err instanceof ApiError && err.message ? err.message : translate('settings.appPasswords.loadFailed'),
        })
      })
    return () => {
      cancelled = true
    }
  }, [accountId, version, offline])

  const current = loaded !== null && loaded.for === accountId ? loaded : null
  const reload = useCallback(() => setVersion((value) => value + 1), [])
  const unavailableReason =
    current?.kind === 'unavailable' ? t('settings.appPasswords.unavailable') : current?.kind === 'list' ? offlineReason : undefined

  async function confirmRemove() {
    if (removing === null) return
    const startedAt = Date.now()
    const target = removing
    setConfirming(false)
    try {
      await removeAppPassword(accountId, target.id)
      notify({ tone: 'success', text: t('settings.appPasswords.removed', { name: target.name }), startedAt })
    } catch (err) {
      // Already gone is what was asked for.
      if (!(err instanceof ApiError && err.code === 'not_found')) {
        notify({
          tone: 'danger',
          text: err instanceof ApiError && err.message ? err.message : t('settings.appPasswords.removeFailed'),
          startedAt,
        })
      }
    } finally {
      reload()
    }
  }

  return (
    <section className="flex max-w-2xl flex-col gap-3" aria-labelledby={`${id}-title`}>
      <h3 id={`${id}-title`} className="mt-4 text-base font-semibold">
        {t('settings.appPasswords.title')}
      </h3>

      {accounts && accounts.length > 1 && (
        <div className="flex max-w-lg flex-col gap-1.5">
          <Label htmlFor={`${id}-account`}>{t('settings.shared.account')}</Label>
          <Select
            value={accountId}
            onValueChange={(value) => {
              if (value) setPickedAccountId(value)
            }}
            items={accounts.map((account) => ({ value: account.id, label: accountAddress(account) }))}
          >
            <SelectTrigger id={`${id}-account`} className="w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {accounts.map((account) => (
                <SelectItem key={account.id} value={account.id}>
                  <span className="truncate">{accountAddress(account)}</span>
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
      )}

      {current?.kind === 'error' && (
        <div role="alert" className="flex flex-wrap items-center gap-2 text-sm text-destructive">
          <span>{current.message}</span>
          <Button type="button" variant="outline" size="xs" onClick={reload}>
            {t('settings.shared.retry')}
          </Button>
        </div>
      )}

      {accountId && current === null && (
        <div role="status">
          <span className="sr-only">{t('settings.appPasswords.loading')}</span>
          <Skeleton className="h-16 w-full rounded-lg" />
        </div>
      )}

      {current?.kind === 'unavailable' && <p className="text-sm text-muted-foreground">{t('settings.appPasswords.unavailable')}</p>}

      {current?.kind === 'list' && current.items.length === 0 && (
        <p className="text-sm text-muted-foreground">{t('settings.appPasswords.none')}</p>
      )}

      {current?.kind === 'list' && current.items.length > 0 && (
        <ul className="flex flex-col divide-y rounded-lg border">
          {current.items.map((item) => (
            <AppPasswordRow
              key={item.id}
              item={item}
              offlineReason={offlineReason}
              onRemove={() => {
                setRemoving(item)
                setConfirming(true)
              }}
            />
          ))}
        </ul>
      )}

      {(current?.kind === 'list' || current?.kind === 'unavailable') && (
        <div>
          <UnavailableIf reason={unavailableReason}>
            <Button type="button" variant="outline" size="sm" className="pointer-coarse:h-11" onClick={() => setCreating(true)}>
              {t('settings.appPasswords.create')}
            </Button>
          </UnavailableIf>
        </div>
      )}

      {/* Stays mounted while the list reloads behind it, so a failed reload can't take the password away. */}
      {accountId && (
        <CreateAppPasswordDialog
          open={creating}
          onOpenChange={setCreating}
          accountId={accountId}
          taken={current?.kind === 'list' ? current.items.map((item) => item.name) : null}
          onCreated={reload}
        />
      )}

      <AlertDialog open={confirming} onOpenChange={setConfirming}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle className="break-words">{t('settings.appPasswords.removeConfirm', { name: removing?.name ?? '' })}</AlertDialogTitle>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction variant="destructive" onClick={() => void confirmRemove()}>
              {t('settings.appPasswords.remove')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </section>
  )
}

function AppPasswordRow({ item, offlineReason, onRemove }: { item: AppPassword; offlineReason: string | undefined; onRemove: () => void }) {
  const t = useT()
  const clock = useClock()
  return (
    <li className="flex flex-col gap-2 px-4 py-3 sm:flex-row sm:items-center sm:justify-between sm:gap-4">
      <div className="flex min-w-0 flex-col gap-0.5">
        <div className="flex flex-wrap items-center gap-2">
          <span className="min-w-0 text-sm font-medium break-words">{item.name}</span>
          <StatusBadge tone="neutral">{t(SCOPE_LABEL[item.scope])}</StatusBadge>
        </div>
        <span className="text-xs break-words text-muted-foreground">
          <time dateTime={item.createdAt} title={formatFullDate(item.createdAt, undefined, clock)}>
            {t('settings.appPasswords.created', { date: formatMessageDate(item.createdAt, undefined, undefined, clock) })}
          </time>
          {' · '}
          {item.lastUsedAt === null ? (
            t('settings.appPasswords.neverUsed')
          ) : (
            <time dateTime={item.lastUsedAt} title={formatFullDate(item.lastUsedAt, undefined, clock)}>
              {item.lastAddress
                ? t('settings.appPasswords.lastUsedFrom', {
                    date: formatMessageDate(item.lastUsedAt, undefined, undefined, clock),
                    address: item.lastAddress,
                  })
                : t('settings.appPasswords.lastUsed', { date: formatMessageDate(item.lastUsedAt, undefined, undefined, clock) })}
            </time>
          )}
        </span>
      </div>
      <div className="shrink-0">
        <UnavailableIf reason={offlineReason}>
          <Button
            type="button"
            variant="outline"
            size="sm"
            className="pointer-coarse:h-11"
            aria-label={t('settings.appPasswords.removeNamed', { name: item.name })}
            onClick={onRemove}
          >
            {t('settings.appPasswords.remove')}
          </Button>
        </UnavailableIf>
      </div>
    </li>
  )
}

interface CreateAppPasswordDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  accountId: string
  /** Set when the place asking knows what it is for, as the calendar's phone setup; else the person picks. */
  scope?: AppPasswordScope
  /** The names the mailbox already has, refused before verifying; `null` when not known. */
  taken: readonly string[] | null
  onCreated?: () => void
}

/** Create: the name and what it is for, then verifying, then the password once. */
export function CreateAppPasswordDialog({ open, onOpenChange, accountId, scope, taken, onCreated }: CreateAppPasswordDialogProps) {
  const t = useT()
  const [shown, setShown] = useState(false)
  return (
    <Dialog
      open={open}
      // A stray click beside the password would lose it for good; Done, Esc and the close button still close.
      disablePointerDismissal={shown}
      onOpenChange={(next) => {
        if (!next) setShown(false)
        onOpenChange(next)
      }}
    >
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>{t('settings.appPasswords.createTitle')}</DialogTitle>
        </DialogHeader>
        <CreateSteps
          accountId={accountId}
          scope={scope}
          taken={taken}
          onShown={() => {
            setShown(true)
            onCreated?.()
          }}
          close={() => {
            setShown(false)
            onOpenChange(false)
          }}
        />
      </DialogContent>
    </Dialog>
  )
}

interface CreateStepsProps {
  accountId: string
  scope: AppPasswordScope | undefined
  taken: readonly string[] | null
  onShown: () => void
  close: () => void
}

function CreateSteps({ accountId, scope: fixedScope, taken, onShown, close }: CreateStepsProps) {
  const t = useT()
  const id = useId()
  const offlineReason = useOfflineReason()
  const [stage, setStage] = useState<'details' | 'verify'>('details')
  const [name, setName] = useState('')
  const [scope, setScope] = useState<AppPasswordScope | null>(fixedScope ?? null)
  const [nameError, setNameError] = useState<string | null>(null)
  const [scopeError, setScopeError] = useState(false)

  function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const typed = name.trim()
    if (typed === '' || typed.length > NAME_MAX) {
      setNameError(t('settings.appPasswords.nameLength', { count: NAME_MAX }))
      return
    }
    if (taken?.includes(typed)) {
      setNameError(t('settings.appPasswords.nameTaken'))
      return
    }
    if (scope === null) {
      setScopeError(true)
      return
    }
    setNameError(null)
    setName(typed)
    setStage('verify')
  }

  /** Back to the name, saying why: the server refused it. */
  function refuseName(message: string) {
    setNameError(message)
    setStage('details')
  }

  if (stage === 'verify' && scope !== null) {
    return (
      <VerifySteps action="app_password" close={close}>
        {(step) => <MakeStep step={step} accountId={accountId} name={name} scope={scope} onRefusedName={refuseName} onShown={onShown} />}
      </VerifySteps>
    )
  }

  return (
    <form className="flex flex-col gap-4" onSubmit={handleSubmit}>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${id}-name`}>{t('settings.appPasswords.name')}</Label>
        <Input
          id={`${id}-name`}
          required
          autoFocus
          autoComplete="off"
          maxLength={NAME_MAX}
          value={name}
          aria-invalid={nameError !== null}
          aria-describedby={nameError !== null ? `${id}-name-error` : undefined}
          onChange={(event) => {
            setName(event.target.value)
            setNameError(null)
          }}
        />
        {nameError !== null && (
          <p id={`${id}-name-error`} role="alert" className="text-sm text-destructive">
            {nameError}
          </p>
        )}
      </div>
      {fixedScope === undefined && (
        <AnswerGroup<AppPasswordScope>
          question={t('settings.appPasswords.scopeQuestion')}
          headingLevel={3}
          value={scope}
          options={SCOPES.map((value) => ({ value, label: t(SCOPE_LABEL[value]) }))}
          onChoose={(value) => {
            setScope(value)
            setScopeError(false)
          }}
        >
          {scopeError && (
            <p role="alert" className="text-sm text-destructive">
              {t('settings.appPasswords.scopeNeeded')}
            </p>
          )}
        </AnswerGroup>
      )}
      <UnavailableIf reason={offlineReason}>
        <Button type="submit" className="w-full">
          {t('settings.appPasswords.continue')}
        </Button>
      </UnavailableIf>
    </form>
  )
}

interface MakeStepProps {
  step: VerifiedStep
  accountId: string
  name: string
  scope: AppPasswordScope
  onRefusedName: (message: string) => void
  onShown: () => void
}

/** Makes the password with the fresh grant, once (a grant works once, and React may start an effect twice in development). */
function MakeStep({ step, accountId, name, scope, onRefusedName, onShown }: MakeStepProps) {
  const t = useT()
  const [created, setCreated] = useState<CreatedAppPassword | null>(null)
  const [error, setError] = useState<string | null>(null)
  const pending = useRef<(() => void) | null>(() => {
    createAppPassword(accountId, { grant: step.grant, name, scope })
      .then((answer) => {
        setCreated(answer)
        onShown()
      })
      .catch((err: unknown) => {
        if (!(err instanceof ApiError)) {
          setError(translate('settings.appPasswords.createFailed'))
          return
        }
        if (err.code === 'verification_required') step.reverify(translate('settings.security.verifyAgain'))
        else if (err.code === 'exists') onRefusedName(translate('settings.appPasswords.nameTaken'))
        else if (err.code === 'invalid_request' && err.field === 'name') onRefusedName(err.message || translate('settings.appPasswords.nameLength', { count: NAME_MAX }))
        else if (err.code === 'not_supported') setError(translate('settings.appPasswords.unavailable'))
        else setError(err.message || translate('settings.appPasswords.createFailed'))
      })
  })
  useEffect(() => {
    const run = pending.current
    pending.current = null
    run?.()
  }, [])

  if (created !== null) return <CreatedView created={created} onDone={step.close} />
  if (error !== null) return <Notice tone="danger">{error}</Notice>
  return (
    <div role="status" className="flex flex-col gap-2">
      <span className="sr-only">{t('settings.appPasswords.creating')}</span>
      <Skeleton className="h-9 w-full" />
    </div>
  )
}

/** The password, the one time it is seen, and what else the device asks for. */
function CreatedView({ created, onDone }: { created: CreatedAppPassword; onDone: () => void }) {
  const t = useT()
  const id = useId()
  const copy = useCopyText()
  const [copied, setCopied] = useState(false)
  const { settings, scope } = created
  const mail = scope !== 'calendar'
  const calendar = scope !== 'mail' && settings.caldav !== null

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${id}-password`}>{t('settings.appPasswords.password')}</Label>
        <div className="flex gap-2">
          <Input
            id={`${id}-password`}
            readOnly
            autoFocus
            dir="ltr"
            spellCheck={false}
            className="min-w-0 flex-1 font-mono"
            value={created.password}
            onFocus={(event) => event.target.select()}
          />
          <Button
            type="button"
            variant="outline"
            onClick={() =>
              void copy(created.password).then((done) => {
                if (done) setCopied(true)
              })
            }
          >
            {copied ? <CheckIcon /> : <CopyIcon />}
            {copied ? t('settings.appPasswords.copied') : t('settings.appPasswords.copy')}
          </Button>
        </div>
        <p className="text-sm text-muted-foreground">{t('settings.appPasswords.shownOnce')}</p>
      </div>
      <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-1.5 rounded-lg border p-3 text-sm">
        <Setting label={t('settings.appPasswords.username')} value={settings.username} />
        {mail && <ServerSetting label={t('settings.appPasswords.imap')} server={settings.imap} />}
        {mail && <ServerSetting label={t('settings.appPasswords.smtp')} server={settings.smtp} />}
        {calendar && settings.caldav !== null && <Setting label={t('settings.appPasswords.caldav')} value={settings.caldav.url} />}
      </dl>
      <Button type="button" className="w-full" onClick={onDone}>
        {t('settings.appPasswords.done')}
      </Button>
    </div>
  )
}

function Setting({ label, value }: { label: string; value: string }) {
  return (
    <>
      <dt className="text-muted-foreground">{label}</dt>
      <dd dir="ltr" className="min-w-0 break-all select-all">
        {value}
      </dd>
    </>
  )
}

function ServerSetting({ label, server }: { label: string; server: AppPasswordServer }) {
  const t = useT()
  return (
    <>
      <dt className="text-muted-foreground">{label}</dt>
      <dd className="flex min-w-0 flex-col">
        <span dir="ltr" className="break-all select-all">
          {server.host}
        </span>
        <span className="text-muted-foreground">
          {t('settings.appPasswords.portSecurity', {
            port: server.port,
            security: server.tls ? t('settings.appPasswords.tls') : t('settings.appPasswords.starttls'),
          })}
        </span>
      </dd>
    </>
  )
}
