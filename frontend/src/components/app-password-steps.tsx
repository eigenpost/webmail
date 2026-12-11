/**
 * The steps every way of making an app password shares: the name (and what it is for), verifying
 * for `app_password`, making it once with the grant, and showing a password the one time it is seen.
 */
import { useEffect, useId, useRef, useState, type FormEvent, type ReactNode } from 'react'
import { CheckIcon, CopyIcon } from 'lucide-react'
import type { AppPasswordScope, AppPasswordServer, CreatedAppPassword } from '@eigenpost/api/types'
import { AnswerGroup } from '@eigenpost/ui/components/answer-group'
import { Button } from '@eigenpost/ui/components/button'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Notice } from '@eigenpost/ui/components/notice'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { useCopyText } from '@eigenpost/ui/hooks/use-copy-text'
import { VerifySteps, type VerifiedStep } from '@/components/verify-dialog'
import { useOfflineReason } from '@/context/connection-context'
import { ApiError } from '@/lib/api'
import { SCOPE_LABEL } from '@/lib/app-password-scope'
import { t as translate, useT } from '@/i18n'

/** The longest name an app password takes. */
const NAME_MAX = 64

const SCOPES: AppPasswordScope[] = ['mail', 'calendar', 'both']

/** What verifying leads to: the name and scope asked for, and the fresh grant. */
export interface VerifiedDetails {
  step: VerifiedStep
  name: string
  scope: AppPasswordScope
  /** Back to the name, saying why: the server refused it. */
  refuseName: (message: string) => void
}

interface AppPasswordStepsProps {
  /** The name the field starts with. */
  initialName?: string
  /** The name field's label, when the form asks for more than one name. */
  nameLabel?: string
  /** Set when the place asking knows what it is for; else the person picks. */
  scope: AppPasswordScope | undefined
  /** The answer the scope question starts with. */
  initialScope?: AppPasswordScope
  taken: readonly string[] | null
  close: () => void
  /** More fields, under the name. */
  fields?: ReactNode
  /** What to make once verified. */
  children: (details: VerifiedDetails) => ReactNode
}

/** The name (and what it is for), then verifying for `app_password`, then `children` with the grant. */
export function AppPasswordSteps({ initialName = '', nameLabel, scope: fixedScope, initialScope, taken, close, fields, children }: AppPasswordStepsProps) {
  const t = useT()
  const id = useId()
  const offlineReason = useOfflineReason()
  const [stage, setStage] = useState<'details' | 'verify'>('details')
  const [name, setName] = useState(initialName)
  const [scope, setScope] = useState<AppPasswordScope | null>(fixedScope ?? initialScope ?? null)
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
        {(step) => children({ step, name, scope, refuseName })}
      </VerifySteps>
    )
  }

  return (
    <form className="flex flex-col gap-4" onSubmit={handleSubmit}>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${id}-name`}>{nameLabel ?? t('settings.appPasswords.name')}</Label>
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
      {fields}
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

interface MakeOnceProps<T> {
  step: VerifiedStep
  /** Makes the app password with the grant. */
  make: (grant: string) => Promise<T>
  /** The error shown when the failure says nothing itself. */
  failed: string
  onRefusedName: (message: string) => void
  onMade?: (made: T) => void
  children: (made: T) => ReactNode
}

/** Makes the app password with the fresh grant, once (a grant works once, and React may start an effect twice in development). */
export function MakeOnce<T>({ step, make, failed, onRefusedName, onMade, children }: MakeOnceProps<T>) {
  const t = useT()
  const [made, setMade] = useState<{ value: T } | null>(null)
  const [error, setError] = useState<string | null>(null)
  const pending = useRef<(() => void) | null>(() => {
    make(step.grant)
      .then((answer) => {
        setMade({ value: answer })
        onMade?.(answer)
      })
      .catch((err: unknown) => {
        if (!(err instanceof ApiError)) {
          setError(failed)
          return
        }
        if (err.code === 'verification_required') step.reverify(translate('settings.security.verifyAgain'))
        else if (err.code === 'exists') onRefusedName(translate('settings.appPasswords.nameTaken'))
        else if (err.code === 'invalid_request' && err.field === 'name') onRefusedName(err.message || translate('settings.appPasswords.nameLength', { count: NAME_MAX }))
        else if (err.code === 'not_supported') setError(translate('settings.appPasswords.unavailable'))
        else setError(err.message || failed)
      })
  })
  useEffect(() => {
    const run = pending.current
    pending.current = null
    run?.()
  }, [])

  if (made !== null) return children(made.value)
  if (error !== null) return <Notice tone="danger">{error}</Notice>
  return (
    <div role="status" className="flex flex-col gap-2">
      <span className="sr-only">{t('settings.appPasswords.creating')}</span>
      <Skeleton className="h-9 w-full" />
    </div>
  )
}

/** The password, the one time it is seen, what else the device asks for, and `children` before Done. */
export function CreatedView({ created, onDone, children }: { created: CreatedAppPassword; onDone: () => void; children?: ReactNode }) {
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
      {children}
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
