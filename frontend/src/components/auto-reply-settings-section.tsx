/**
 * Settings → Auto-reply (specs/023 US1, contracts/ui.md): one account's out-of-office reply,
 * kept by the mail server in the account's filter script, so it answers while Imapio is
 * closed. The account is picked as in Folders: the shown mailbox's account, else the primary.
 */
import { useId, useState, type FormEvent } from 'react'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { useNotify } from '@/context/notify-context'
import { useAccounts } from '@/hooks/use-accounts'
import { useAutoReply } from '@/hooks/use-auto-reply'
import { useSession } from '@/hooks/use-session'
import { accountAddress } from '@/lib/account-address'
import { ApiError, saveAutoReply } from '@/lib/api'
import type { AutoReply, AutoReplyInput } from '@/lib/api-types'
import { formatCalendarDay } from '@/lib/format-date'

const SUBJECT_MAX = 200
const BODY_MAX = 4000

export function AutoReplySettingsSection() {
  const { activeAccountId } = useSession()
  const { data: accounts, error: accountsError } = useAccounts()
  const [pickedAccountId, setPickedAccountId] = useState<string | null>(null)
  const accountId =
    (pickedAccountId !== null && accounts?.some((a) => a.id === pickedAccountId) ? pickedAccountId : null) ??
    activeAccountId ??
    accounts?.find((a) => a.isPrimary)?.id ??
    accounts?.[0]?.id ??
    ''
  const { data, error, setData } = useAutoReply(accountId)
  const formId = useId()

  return (
    <div className="flex flex-col gap-4">
      <header className="flex flex-col gap-0.5">
        <h2 className="text-lg font-semibold">Auto-reply</h2>
        <p className="text-xs text-muted-foreground">Answers new mail while you&apos;re away.</p>
      </header>

      {accounts && accounts.length > 1 && (
        <div className="flex max-w-lg flex-col gap-1.5">
          <Label htmlFor={`${formId}-account`}>Account</Label>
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

      {accountId && data === null && error === null && (
        <div className="flex max-w-lg flex-col gap-2" role="status">
          <span className="sr-only">Loading auto-reply…</span>
          <Skeleton className="h-64 rounded-lg" />
        </div>
      )}

      {data && !data.available && <p className="text-sm text-muted-foreground">Not available for this account.</p>}

      {data && data.available && (
        <AutoReplyForm key={accountId} accountId={accountId} initial={data} onSaved={setData} />
      )}
    </div>
  )
}

interface AutoReplyFormProps {
  accountId: string
  initial: Extract<AutoReply, { available: true }>
  onSaved: (value: AutoReply) => void
}

function AutoReplyForm({ accountId, initial, onSaved }: AutoReplyFormProps) {
  const notify = useNotify()
  const id = useId()
  const [on, setOn] = useState(initial.on)
  const [subject, setSubject] = useState(initial.subject)
  const [body, setBody] = useState(initial.body)
  const [start, setStart] = useState(initial.start ?? '')
  const [end, setEnd] = useState(initial.end ?? '')
  const [days, setDays] = useState(String(initial.days))
  const [saving, setSaving] = useState(false)
  const [formError, setFormError] = useState<string | null>(null)

  async function handleSubmit(event: FormEvent) {
    event.preventDefault()
    const input: AutoReplyInput = { on, subject: subject.trim(), body, days: Number(days) }
    if (initial.dates && start) input.start = start
    if (initial.dates && end) input.end = end
    setSaving(true)
    setFormError(null)
    try {
      onSaved(await saveAutoReply(accountId, input))
      notify({ tone: 'success', text: 'Auto-reply saved' })
    } catch (err) {
      setFormError(err instanceof ApiError && err.message ? err.message : 'Auto-reply not saved')
    } finally {
      setSaving(false)
    }
  }

  return (
    <form onSubmit={(event) => void handleSubmit(event)} className="flex max-w-lg flex-col gap-4">
      <div className="flex flex-col gap-1">
        <div className="flex items-center gap-2">
          <Switch id={`${id}-on`} checked={on} onCheckedChange={setOn} />
          <Label htmlFor={`${id}-on`}>Auto-reply</Label>
        </div>
        {initial.on && initial.ended && initial.end && (
          <p className="text-xs text-muted-foreground">Ended on {formatCalendarDay(initial.end)}</p>
        )}
      </div>

      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${id}-subject`}>Subject</Label>
        <Input
          id={`${id}-subject`}
          value={subject}
          maxLength={SUBJECT_MAX}
          required
          onChange={(event) => setSubject(event.target.value)}
        />
      </div>

      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${id}-body`}>Message</Label>
        <Textarea
          id={`${id}-body`}
          rows={8}
          value={body}
          maxLength={BODY_MAX}
          required
          onChange={(event) => setBody(event.target.value)}
        />
      </div>

      {initial.dates && (
        <div className="grid gap-3 sm:grid-cols-2">
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${id}-start`}>First day</Label>
            <Input
              id={`${id}-start`}
              type="date"
              value={start}
              max={end || undefined}
              onChange={(event) => setStart(event.target.value)}
            />
          </div>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${id}-end`}>Last day</Label>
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
          Reply to each sender once every
        </Label>
        <Input
          id={`${id}-days`}
          type="number"
          min={1}
          max={30}
          required
          className="w-20"
          value={days}
          onChange={(event) => setDays(event.target.value)}
        />
        <span aria-hidden>days</span>
      </div>

      {formError && (
        <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
          {formError}
        </div>
      )}

      <div>
        <Button type="submit" disabled={saving}>
          {saving ? 'Saving…' : 'Save'}
        </Button>
      </div>
    </form>
  )
}
