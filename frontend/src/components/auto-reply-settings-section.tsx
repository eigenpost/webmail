/**
 * An account's Auto-reply (Settings → the account → Auto-reply): its out-of-office reply,
 * kept by the mail server in the account's filter script, so it answers while Eigenpost is
 * closed. Turning it on or off saves at once; the text waits for Save. On an account whose auto-reply its provider manages (Google, Microsoft), or whose mail server has
 * none, the form shows empty and disabled with that reason, and nothing is asked of its server.
 */
import { useId, useRef, useState, type FormEvent } from 'react'
import { Button } from '@eigenpost/ui/components/button'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { Textarea } from '@eigenpost/ui/components/textarea'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { useAutoReply } from '@/hooks/use-auto-reply'
import { featureOffText } from '@/lib/provider-features'
import { ApiError, saveAutoReply } from '@/lib/api'
import type { AccountListItem, AutoReply, AutoReplyInput } from '@eigenpost/api/types'
import { cn } from '@eigenpost/ui/lib/utils'
import { ROWS, SwitchRow } from '@/components/settings/rows'
import { formatCalendarDay } from '@eigenpost/i18n/format-date'
import { useT } from '@/i18n'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { useOfflineReason } from '@/context/connection-context'

const SUBJECT_MAX = 200
const BODY_MAX = 4000
/** Where the days field sits in the "once every N days" phrase. */
const DAYS_SLOT = /\{\{\s*days\s*\}\}/

export function AutoReplySettingsSection({ account }: { account: AccountListItem }) {
  const t = useT()
  const accountId = account.id
  const offReason = featureOffText(account, 'autoReply', t)
  const { data, error, setData } = useAutoReply(offReason === null ? accountId : '')

  return (
    <div className="flex flex-col gap-4">
      {error && (
        <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
          {error.message}
        </div>
      )}

      {offReason !== null && (
        <AutoReplyForm key={accountId} accountId={accountId} initial={MANAGED_INITIAL} onSaved={setData} managedReason={offReason} />
      )}

      {offReason === null && data === null && error === null && (
        <div className="flex flex-col gap-2" role="status">
          <span className="sr-only">{t('settings.autoReply.loading')}</span>
          <Skeleton className="h-64 rounded-xl" />
        </div>
      )}

      {data && !data.available && (
        <AutoReplyForm key={accountId} accountId={accountId} initial={MANAGED_INITIAL} onSaved={setData} managedReason={t('settings.autoReply.unavailable')} />
      )}

      {data && data.available && <AutoReplyForm key={accountId} accountId={accountId} initial={data} onSaved={setData} />}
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
    <form ref={formRef} onSubmit={(event) => void handleSubmit(event)} className="flex flex-col gap-4">
      <fieldset
        disabled={managedReason !== undefined}
        aria-describedby={managedReason !== undefined ? managedId : undefined}
        className={cn(ROWS, 'min-w-0')}
      >
        <SwitchRow
          label={t('settings.autoReply.sendReplies')}
          description={
            managedReason !== undefined ? (
              <span id={managedId}>{managedReason}</span>
            ) : ended ? (
              <span id={endedId}>{t('settings.autoReply.endedOn', { date: formatCalendarDay(ended) })}</span>
            ) : undefined
          }
          checked={on}
          disabled={managedReason !== undefined}
          onChange={(checked) => void handleSwitch(checked)}
        />

        <div className="flex flex-col gap-4 p-4">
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
        </div>
      </fieldset>

      {formError && (
        <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
          {formError}
        </div>
      )}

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
