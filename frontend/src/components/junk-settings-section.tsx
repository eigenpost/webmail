/**
 * Settings → Junk: how strict the bundled mail server's junk filter is for one account, whether
 * it keeps a copy of the mail it refuses (in Refused: the Rejects folder, shown inside Spam), and
 * whether Refused is never emptied. The account is picked as in Filters and Auto-reply: the
 * shown mailbox's account, else the primary. Only the bundled server has these settings; on any
 * other the section stays, disabled, with that reason, so people learn it exists.
 */
import { useEffect, useId, useState, type FormEvent } from 'react'
import { AnswerGroup } from '@eigenpost/ui/components/answer-group'
import { Button } from '@eigenpost/ui/components/button'
import { Label } from '@eigenpost/ui/components/label'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@eigenpost/ui/components/select'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { Switch } from '@eigenpost/ui/components/switch'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { cn } from '@eigenpost/ui/lib/utils'
import { useAccounts } from '@/hooks/use-accounts'
import { useSession } from '@/hooks/use-session'
import { useOffline, useOfflineReason } from '@/context/connection-context'
import { accountAddress } from '@/lib/account-address'
import { ApiError, getJunkSettings, putJunkSettings } from '@/lib/api'
import type { JunkFilter, JunkSettings } from '@eigenpost/api/types'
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
  const [keepRefused, setKeepRefused] = useState(initial?.keepRefused ?? false)
  const [keepRejects, setKeepRejects] = useState(initial?.keepRejects ?? false)
  const [pending, setPending] = useState(false)
  const [formError, setFormError] = useState<string | null>(null)
  const off = unavailableReason !== undefined
  // Save waits for a change from what the server holds.
  // Without copies the server ignores Never empty and reads it as off, so it is compared and sent so.
  const neverEmpty = keepRefused && keepRejects
  const changed =
    filter !== null &&
    (initial === null || filter !== initial.filter || keepRefused !== initial.keepRefused || neverEmpty !== initial.keepRejects)
  const reasonId = `${id}-reason`

  async function handleSubmit(event: FormEvent) {
    event.preventDefault()
    if (pending || off || filter === null) return
    const settings: JunkSettings = { filter, keepRefused, keepRejects: neverEmpty }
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
        <AnswerGroup<JunkFilter>
          question={t('settings.junk.question')}
          headingLevel={3}
          value={filter}
          options={FILTERS.map((option) => ({ value: option.value, label: t(option.label), detail: t(option.detail) }))}
          disabled={off}
          onChoose={setFilter}
        />

        <div className="flex flex-col gap-3">
          <div className="flex items-center gap-2">
            <Switch id={`${id}-copy`} checked={keepRefused} disabled={off} onCheckedChange={setKeepRefused} />
            <Label htmlFor={`${id}-copy`}>{t('settings.junk.keepRefused')}</Label>
          </div>
          <div className="flex items-start gap-2">
            <UnavailableIf reason={!off && !keepRefused ? t('settings.junk.noCopies') : undefined}>
              <Switch
                id={`${id}-keep`}
                checked={neverEmpty}
                disabled={off}
                onCheckedChange={(on) => {
                  if (keepRefused) setKeepRejects(on)
                }}
              />
            </UnavailableIf>
            <div className="flex min-w-0 flex-col gap-0.5">
              <Label htmlFor={`${id}-keep`} className={cn(!keepRefused && 'text-muted-foreground')}>
                {t('settings.junk.keepRejects')}
              </Label>
              {/* The reason is also on the switch for screen readers, so the line itself is hidden from them. */}
              {!off && !keepRefused && (
                <span aria-hidden className="text-[0.8rem] text-muted-foreground">
                  {t('settings.junk.noCopies')}
                </span>
              )}
            </div>
          </div>
        </div>

        {formError && (
          <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
            {formError}
          </div>
        )}
      </fieldset>

      <div>
        <UnavailableIf reason={unavailableReason ?? offlineReason}>
          <Button type="submit" disabled={pending || (!off && !changed)} focusableWhenDisabled>
            {pending ? t('settings.shared.saving') : t('common.save')}
          </Button>
        </UnavailableIf>
      </div>
    </form>
  )
}
