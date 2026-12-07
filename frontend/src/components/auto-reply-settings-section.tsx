/**
 * Settings → Auto-reply: one account's out-of-office reply,
 * kept by the mail server in the account's filter script, so it answers while Eigenpost is
 * closed. The account is picked as in Folders: the shown mailbox's account, else the primary.
 * On an account whose auto-reply its provider manages (Google, Microsoft), or whose mail server has
 * none, the form shows empty and disabled with that reason, and nothing is asked of its server.
 */
import { useId, useRef, useState, type FormEvent } from 'react'
import { Button } from '@eigenpost/ui/components/button'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@eigenpost/ui/components/select'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { Switch } from '@eigenpost/ui/components/switch'
import { Textarea } from '@eigenpost/ui/components/textarea'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { useAccounts } from '@/hooks/use-accounts'
import { useAutoReply } from '@/hooks/use-auto-reply'
import { useSession } from '@/hooks/use-session'
import { accountAddress } from '@/lib/account-address'
import { featureOffText } from '@/lib/provider-features'
import { ApiError, saveAutoReply } from '@/lib/api'
import type { AutoReply, AutoReplyInput } from '@eigenpost/api/types'
import { formatCalendarDay } from '@eigenpost/i18n/format-date'
import { useT } from '@/i18n'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { useOfflineReason } from '@/context/connection-context'

const SUBJECT_MAX = 200
const BODY_MAX = 4000
/** Where the days field sits in the "once every N days" phrase. */
const DAYS_SLOT = /\{\{\s*days\s*\}\}/

export function AutoReplySettingsSection() {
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
  const account = accounts?.find((a) => a.id === accountId)
  const offReason = account === undefined ? null : featureOffText(account, 'autoReply', t)
  const { data, error, setData } = useAutoReply(offReason === null ? accountId : '')
  const formId = useId()

  return (
    <div className="flex flex-col gap-4">
      <header className="flex flex-col gap-0.5">
        <h2 className="text-lg font-semibold">{t('settings.section.autoReply')}</h2>
        <p className="text-xs text-muted-foreground">{t('settings.autoReply.description')}</p>
      </header>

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

      {(error ?? (!accountId ? accountsError : null)) && (
        <div role="alert" className="max-w-lg rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
          {(error ?? accountsError)?.message}
        </div>
      )}

      {offReason !== null && (
        <AutoReplyForm
          key={accountId}
          accountId={accountId}
          initial={MANAGED_INITIAL}
          onSaved={setData}
          managedReason={offReason}
        />
      )}

      {accountId && offReason === null && data === null && error === null && (
        <div className="flex max-w-lg flex-col gap-2" role="status">
          <span className="sr-only">{t('settings.autoReply.loading')}</span>
          <Skeleton className="h-64 rounded-lg" />
        </div>
      )}

      {data && !data.available && <p className="text-sm text-muted-foreground">{t('settings.autoReply.unavailable')}</p>}

      {data && data.available && (
        <AutoReplyForm key={accountId} accountId={accountId} initial={data} onSaved={setData} />
      )}
    </div>
  )
}

/** What a managed account's form shows: nothing set, the server's usual interval. */
const MANAGED_INITIAL: Extract<AutoReply, { available: true }> = {
  available: true,
  on: false,
  subject: '',
  body: '',
  days: 7,
  dates: false,
  ended: false,
  scheduled: false,
}

interface AutoReplyFormProps {
  accountId: string
  initial: Extract<AutoReply, { available: true }>
  onSaved: (value: AutoReply) => void
  /** Set when auto-reply can't be set here (managed at the provider, or not on the server): every control is off, for this reason. */
  managedReason?: string
}

function AutoReplyForm({ accountId, initial, onSaved, managedReason }: AutoReplyFormProps) {
  const t = useT()
  const offlineReason = useOfflineReason()
  const notify = useNotify()
  const id = useId()
  const [on, setOn] = useState(initial.on)
  const [subject, setSubject] = useState(initial.subject)
  const [body, setBody] = useState(initial.body)
  const [start, setStart] = useState(initial.start ?? '')
  const [end, setEnd] = useState(initial.end ?? '')
  const [days, setDays] = useState(String(initial.days))
  // Which control's save is running; there is one at a time.
  const [pending, setPending] = useState<'switch' | 'save' | null>(null)
  const [formError, setFormError] = useState<string | null>(null)
  const formRef = useRef<HTMLFormElement>(null)
  const endedId = `${id}-ended`
  const ended = initial.on && initial.ended && initial.end

  /** The fields as shown. */
  function fields(nextOn: boolean): AutoReplyInput {
    const input: AutoReplyInput = { on: nextOn, subject: subject.trim(), body, days: Number(days) }
    if (initial.dates && start) input.start = start
    if (initial.dates && end) input.end = end
    return input
  }

  /** What's stored, turned off: half-typed text neither goes out nor stops the switch. */
  function storedOff(): AutoReplyInput {
    const input: AutoReplyInput = { on: false, subject: initial.subject, body: initial.body, days: initial.days }
    if (initial.start) input.start = initial.start
    if (initial.end) input.end = initial.end
    return input
  }

  async function save(kind: 'switch' | 'save', input: AutoReplyInput): Promise<boolean> {
    setPending(kind)
    setFormError(null)
    try {
      onSaved(await saveAutoReply(accountId, input))
      return true
    } catch (err) {
      setFormError(err instanceof ApiError && err.message ? err.message : t('settings.autoReply.notSaved'))
      return false
    } finally {
      setPending(null)
    }
  }

  async function handleSwitch(next: boolean) {
    // Not `disabled`: the switch keeps focus while its save runs.
    if (pending !== null) return
    setOn(next)
    // Already what the server has: on was never saved, for want of valid fields.
    if (next === initial.on) return
    // Invalid fields: on stays local, and Save shows what's missing.
    if (next && !(formRef.current?.checkValidity() && subject.trim() !== '')) return
    if (!(await save('switch', next ? fields(true) : storedOff()))) setOn(!next)
  }

  async function handleSubmit(event: FormEvent) {
    event.preventDefault()
    if (pending !== null) return
    if (await save('save', fields(on))) notify({ tone: 'success', text: t('settings.autoReply.saved') })
  }

  // One phrase around the field, its plural form picked by the number typed.
  const [beforeDays, afterDays = ''] = t('settings.autoReply.every', { count: Number(days) }).split(DAYS_SLOT)

  const managedId = `${id}-managed`

  return (
    <form ref={formRef} onSubmit={(event) => void handleSubmit(event)} className="flex max-w-lg flex-col gap-4">
      {managedReason !== undefined && (
        <p id={managedId} className="text-sm text-muted-foreground">
          {managedReason}
        </p>
      )}
      <fieldset
        disabled={managedReason !== undefined}
        aria-describedby={managedReason !== undefined ? managedId : undefined}
        className="flex min-w-0 flex-col gap-4"
      >
        <div className="flex flex-col gap-1">
          <div className="flex items-center gap-2">
            <Switch
              id={`${id}-on`}
              checked={on}
              aria-describedby={ended ? endedId : undefined}
              onCheckedChange={(checked) => void handleSwitch(checked)}
            />
            <Label htmlFor={`${id}-on`}>{t('settings.section.autoReply')}</Label>
          </div>
          {ended && (
            <p id={endedId} className="text-xs text-muted-foreground">
              {t('settings.autoReply.endedOn', { date: formatCalendarDay(ended) })}
            </p>
          )}
        </div>

        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${id}-subject`}>{t('settings.autoReply.subject')}</Label>
          <Input
            id={`${id}-subject`}
            value={subject}
            maxLength={SUBJECT_MAX}
            required
            onChange={(event) => setSubject(event.target.value)}
          />
        </div>

        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${id}-body`}>{t('settings.autoReply.message')}</Label>
          <Textarea
            id={`${id}-body`}
            className="min-h-48"
            value={body}
            maxLength={BODY_MAX}
            required
            onChange={(event) => setBody(event.target.value)}
          />
        </div>

        {initial.dates && (
          <div className="grid gap-3 sm:grid-cols-2">
            <div className="flex flex-col gap-1.5">
              <Label htmlFor={`${id}-start`}>{t('settings.autoReply.firstDay')}</Label>
              <Input
                id={`${id}-start`}
                type="date"
                value={start}
                max={end || undefined}
                onChange={(event) => setStart(event.target.value)}
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor={`${id}-end`}>{t('settings.autoReply.lastDay')}</Label>
              <Input
                id={`${id}-end`}
                type="date"
                value={end}
                min={start || undefined}
                onChange={(event) => setEnd(event.target.value)}
              />
            </div>
          </div>
        )}

        <div className="flex flex-wrap items-center gap-2 text-sm">
          <Label htmlFor={`${id}-days`} className="font-normal">
            {beforeDays.trim()}
          </Label>
          <Input
            id={`${id}-days`}
            type="number"
            min={1}
            max={30}
            required
            className="w-16"
            aria-describedby={`${id}-days-unit`}
            value={days}
            onChange={(event) => setDays(event.target.value)}
          />
          <span id={`${id}-days-unit`}>{afterDays.trim()}</span>
        </div>

        {formError && (
          <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
            {formError}
          </div>
        )}
      </fieldset>

      <div>
        <UnavailableIf reason={managedReason ?? offlineReason}>
          <Button type="submit" disabled={pending !== null} focusableWhenDisabled>
            {pending === 'save' ? t('settings.shared.saving') : t('common.save')}
          </Button>
        </UnavailableIf>
      </div>
    </form>
  )
}
