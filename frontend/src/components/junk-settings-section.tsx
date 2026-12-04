/**
 * Settings → Junk: how strict the bundled mail server's junk filter is for one account, and
 * whether the mail it refuses stays in Rejects. The account is picked as in Filters and
 * Auto-reply: the shown mailbox's account, else the primary. Only the bundled server has these
 * settings; on any other the section stays, disabled, with that reason, so people learn it exists.
 */
import { useEffect, useId, useState, type FormEvent } from 'react'
import { Button } from '@imapio/ui/components/button'
import { Label } from '@imapio/ui/components/label'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@imapio/ui/components/select'
import { Skeleton } from '@imapio/ui/components/skeleton'
import { Switch } from '@imapio/ui/components/switch'
import { UnavailableIf } from '@imapio/ui/components/unavailable'
import { useNotify } from '@imapio/ui/lib/notify'
import { cn } from '@imapio/ui/lib/utils'
import { useAccounts } from '@/hooks/use-accounts'
import { useSession } from '@/hooks/use-session'
import { useOffline, useOfflineReason } from '@/context/connection-context'
import { accountAddress } from '@/lib/account-address'
import { ApiError, getJunkSettings, putJunkSettings } from '@/lib/api'
import type { JunkFilter, JunkSettings } from '@imapio/api/types'
import { useT, type TranslationKey } from '@/i18n'

const FILTERS: ReadonlyArray<{ value: JunkFilter; label: TranslationKey; detail: TranslationKey }> = [
  { value: 'off', label: 'settings.junk.off', detail: 'settings.junk.offDetail' },
  { value: 'normal', label: 'settings.junk.normal', detail: 'settings.junk.normalDetail' },
  { value: 'strict', label: 'settings.junk.strict', detail: 'settings.junk.strictDetail' },
]

/** One account's junk settings as loaded: the settings, the server isn't the bundled one, or a failure. */
type Loaded =
  | { for: string; kind: 'settings'; settings: JunkSettings }
  | { for: string; kind: 'unavailable' }
  | { for: string; kind: 'error'; message: string }

export function JunkSettingsSection() {
  const t = useT()
  const { activeAccountId } = useSession()
  const { data: accounts, error: accountsError } = useAccounts()
  const [pickedAccountId, setPickedAccountId] = useState<string | null>(null)
  const accountId =
    (pickedAccountId !== null && accounts?.some((a) => a.id === pickedAccountId) ? pickedAccountId : null) ??
    activeAccountId ??
    accounts?.find((a) => a.isPrimary)?.id ??
    accounts?.[0]?.id ??
    ''
  const formId = useId()
  const [loaded, setLoaded] = useState<Loaded | null>(null)
  const [version, setVersion] = useState(0)

  // Offline there's nothing to ask; coming back loads it again.
  const offline = useOffline()
  useEffect(() => {
    if (!accountId || offline) return
    let cancelled = false
    getJunkSettings(accountId)
      .then((settings) => {
        if (!cancelled) setLoaded({ for: accountId, kind: 'settings', settings })
      })
      .catch((err: unknown) => {
        if (cancelled) return
        if (err instanceof ApiError && err.code === 'needs_bundled_server') {
          setLoaded({ for: accountId, kind: 'unavailable' })
          return
        }
        setLoaded({ for: accountId, kind: 'error', message: err instanceof Error && err.message ? err.message : t('settings.junk.loadFailed') })
      })
    return () => {
      cancelled = true
    }
  }, [accountId, version, offline, t])

  const current = loaded !== null && loaded.for === accountId ? loaded : null

  return (
    <div className="flex flex-col gap-4">
      <h2 className="text-lg font-semibold">{t('settings.section.junk')}</h2>

      {accounts && accounts.length > 1 && (
        <div className="flex max-w-lg flex-col gap-1.5">
          <Label htmlFor={`${formId}-account`}>{t('settings.shared.account')}</Label>
          <Select
            value={accountId}
            onValueChange={(value) => {
              if (value) setPickedAccountId(value)
            }}
            items={accounts.map((account) => ({ value: account.id, label: accountAddress(account) }))}
          >
            <SelectTrigger id={`${formId}-account`} className="w-full">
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

      {!accountId && accountsError && (
        <div role="alert" className="max-w-lg rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
          {accountsError.message}
        </div>
      )}

      {current?.kind === 'error' && (
        <div role="alert" className="flex max-w-lg flex-wrap items-center gap-2 text-sm text-destructive">
          <span>{current.message}</span>
          <Button type="button" variant="outline" size="xs" onClick={() => setVersion((v) => v + 1)}>
            {t('settings.shared.retry')}
          </Button>
        </div>
      )}

      {accountId && current === null && (
        <div className="flex max-w-lg flex-col gap-2" role="status">
          <span className="sr-only">{t('settings.junk.loading')}</span>
          <Skeleton className="h-56 rounded-lg" />
        </div>
      )}

      {current?.kind === 'unavailable' && (
        <JunkForm key={accountId} accountId={accountId} initial={null} unavailableReason={t('settings.junk.needsBundled')} />
      )}

      {current?.kind === 'settings' && (
        <JunkForm
          key={accountId}
          accountId={accountId}
          initial={current.settings}
          onSaved={(settings) => setLoaded({ for: accountId, kind: 'settings', settings })}
        />
      )}
    </div>
  )
}

interface JunkFormProps {
  accountId: string
  /** `null` when the account has no junk settings here: nothing is chosen. */
  initial: JunkSettings | null
  onSaved?: (settings: JunkSettings) => void
  /** Set when the account isn't on the bundled server: every control is off, for this reason. */
  unavailableReason?: string
}

function JunkForm({ accountId, initial, onSaved, unavailableReason }: JunkFormProps) {
  const t = useT()
  const notify = useNotify()
  const offlineReason = useOfflineReason()
  const id = useId()
  const [filter, setFilter] = useState<JunkFilter | null>(initial?.filter ?? null)
  const [keepRejects, setKeepRejects] = useState(initial?.keepRejects ?? false)
  const [pending, setPending] = useState(false)
  const [formError, setFormError] = useState<string | null>(null)
  const off = unavailableReason !== undefined
  const reasonId = `${id}-reason`

  async function handleSubmit(event: FormEvent) {
    event.preventDefault()
    if (pending || off || filter === null) return
    const settings: JunkSettings = { filter, keepRejects }
    setPending(true)
    setFormError(null)
    try {
      await putJunkSettings(accountId, settings)
      onSaved?.(settings)
      notify({ tone: 'success', text: t('settings.junk.saved') })
    } catch (err) {
      setFormError(
        err instanceof ApiError && err.code === 'needs_bundled_server'
          ? t('settings.junk.needsBundled')
          : err instanceof ApiError && err.message
            ? err.message
            : t('settings.junk.notSaved'),
      )
    } finally {
      setPending(false)
    }
  }

  return (
    <form onSubmit={(event) => void handleSubmit(event)} className="flex max-w-lg flex-col gap-5">
      {off && (
        <p id={reasonId} className="text-sm text-muted-foreground">
          {unavailableReason}
        </p>
      )}
      <fieldset disabled={off} aria-describedby={off ? reasonId : undefined} className="flex min-w-0 flex-col gap-5">
        <fieldset className="flex min-w-0 flex-col gap-1">
          <legend className="mb-1 text-sm font-medium">{t('settings.junk.question')}</legend>
          {FILTERS.map((option) => (
            <label
              key={option.value}
              className={cn('flex items-start gap-3 py-1.5', off ? 'cursor-not-allowed opacity-60' : 'cursor-pointer')}
            >
              <input
                type="radio"
                name={`${id}-filter`}
                value={option.value}
                checked={filter === option.value}
                aria-describedby={`${id}-${option.value}`}
                className="mt-0.5 size-4 shrink-0 accent-primary outline-ring focus-visible:outline-2 focus-visible:outline-offset-2 pointer-coarse:size-5"
                onChange={() => setFilter(option.value)}
              />
              <span className="flex min-w-0 flex-col gap-0.5 text-sm">
                <span className="font-medium">{t(option.label)}</span>
                <span id={`${id}-${option.value}`} className="text-xs text-muted-foreground">
                  {t(option.detail)}
                </span>
              </span>
            </label>
          ))}
        </fieldset>

        <div className="flex items-center gap-2">
          <Switch id={`${id}-keep`} checked={keepRejects} disabled={off} onCheckedChange={setKeepRejects} />
          <Label htmlFor={`${id}-keep`}>{t('settings.junk.keepRejects')}</Label>
        </div>

        {formError && (
          <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
            {formError}
          </div>
        )}
      </fieldset>

      <div>
        <UnavailableIf reason={unavailableReason ?? offlineReason}>
          <Button type="submit" disabled={pending || (!off && filter === null)} focusableWhenDisabled>
            {pending ? t('settings.shared.saving') : t('common.save')}
          </Button>
        </UnavailableIf>
      </div>
    </form>
  )
}
