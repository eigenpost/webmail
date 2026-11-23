import { useCallback, useEffect, useId, useState, type FormEvent } from 'react'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Notice } from '@/components/ui/notice'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'
import { useNotify } from '@/context/notify-context'
import {
  ApiError,
  cancelInvitation,
  createInvitation,
  listInvitations,
  resendInvitation,
  type Invitation,
} from '@/lib/api'
import { formatFullDate } from '@/lib/format-date'

// A dot-atom local part: the characters an address may carry unquoted, dots only between them.
const LOCAL_PART = /^[A-Za-z0-9!#$%&'*+/=?^_`{|}~-]+(\.[A-Za-z0-9!#$%&'*+/=?^_`{|}~-]+)*$/

function validLocalPart(name: string): boolean {
  return name.length <= 64 && LOCAL_PART.test(name)
}

const stateLabel: Record<Invitation['state'], string> = {
  pending: 'Waiting',
  accepted: 'Accepted',
  expired: 'Expired',
}

/**
 * Settings → Invitations, administrators only. An invitation goes to the person's own address,
 * which becomes the new mailbox's recovery address; the mailbox is created when they accept.
 */
export function InvitationsSection() {
  const [invitations, setInvitations] = useState<Invitation[] | null>(null)
  const [domains, setDomains] = useState<string[] | null>(null)
  const [unsupportedCode, setUnsupportedCode] = useState(false)
  const [loadError, setLoadError] = useState<string | null>(null)
  const [name, setName] = useState('')
  const [pickedDomain, setPickedDomain] = useState('')
  const [recovery, setRecovery] = useState('')
  const [error, setError] = useState<{ field: 'address' | 'recovery'; text: string } | null>(null)
  const [busy, setBusy] = useState(false)
  const id = useId()
  const notify = useNotify()

  const load = useCallback(() => {
    listInvitations()
      .then((list) => {
        setInvitations(list.invitations)
        setDomains(list.domains)
        setLoadError(null)
      })
      .catch((err: unknown) => {
        if (err instanceof ApiError && err.code === 'unsupported') setUnsupportedCode(true)
        else setLoadError(err instanceof ApiError && err.message ? err.message : 'Could not load invitations')
      })
  }, [])

  useEffect(load, [load])

  const unsupported = unsupportedCode || (domains !== null && domains.length === 0)
  const domainList = domains ?? []
  const domain = domainList.includes(pickedDomain) ? pickedDomain : domainList.length === 1 ? domainList[0] : ''
  const trimmedName = name.trim()
  const address = trimmedName && domain ? `${trimmedName}@${domain}` : ''

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const startedAt = Date.now()
    if (!validLocalPart(trimmedName)) {
      setError({ field: 'address', text: 'Not a valid user name.' })
      return
    }
    if (!domain) {
      setError({ field: 'address', text: 'Choose a domain.' })
      return
    }
    setError(null)
    setBusy(true)
    try {
      await createInvitation(address, recovery.trim())
      notify({ tone: 'success', text: `Invitation sent to ${recovery.trim()}`, startedAt })
      setName('')
      setRecovery('')
      load()
    } catch (err) {
      const code = err instanceof ApiError ? err.code : undefined
      const text = err instanceof ApiError && err.message ? err.message : 'Could not send the invitation'
      if (code === 'address_taken' || code === 'domain_not_allowed') setError({ field: 'address', text })
      else if (code === 'invalid_address') setError({ field: 'recovery', text: 'Use a valid address outside the new mailbox.' })
      else notify({ tone: 'danger', text, startedAt })
    } finally {
      setBusy(false)
    }
  }

  async function act(invitation: Invitation, action: 'resend' | 'cancel') {
    const startedAt = Date.now()
    try {
      if (action === 'resend') {
        await resendInvitation(invitation.id)
        notify({ tone: 'success', text: `Invitation sent again to ${invitation.recoveryAddress}`, startedAt })
      } else {
        await cancelInvitation(invitation.id)
        notify({ tone: 'success', text: 'Invitation cancelled', startedAt })
      }
      load()
    } catch (err) {
      notify({ tone: 'danger', text: err instanceof ApiError && err.message ? err.message : 'Could not update the invitation', startedAt })
    }
  }

  return (
    <div className="flex flex-col gap-6">
      <header>
        <h2 className="text-lg font-semibold">Invitations</h2>
      </header>

      {unsupported && <Notice tone="neutral">Invitations aren't set up on this server.</Notice>}

      <fieldset disabled={unsupported} className="contents">
        <form className="flex max-w-sm flex-col gap-3" onSubmit={(event) => void handleSubmit(event)}>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${id}-name`}>New mailbox</Label>
            <div className="flex items-center gap-1.5">
              <Input
                id={`${id}-name`}
                required
                autoComplete="off"
                spellCheck={false}
                className="min-w-0 flex-1"
                value={name}
                aria-invalid={error?.field === 'address'}
                aria-describedby={error?.field === 'address' ? `${id}-address-error` : address ? `${id}-address` : undefined}
                onChange={(event) => setName(event.target.value)}
              />
              <span aria-hidden="true" className="text-sm text-muted-foreground">
                @
              </span>
              <Select
                value={domain || null}
                onValueChange={(value) => {
                  if (value) setPickedDomain(value)
                }}
                items={domainList.map((item) => ({ value: item, label: item }))}
              >
                <SelectTrigger aria-label="Domain" className="max-w-[60%]">
                  <SelectValue placeholder="Domain" />
                </SelectTrigger>
                <SelectContent>
                  {domainList.map((item) => (
                    <SelectItem key={item} value={item}>
                      <span className="truncate">{item}</span>
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            {address && (
              <p id={`${id}-address`} className="text-sm break-all text-muted-foreground">
                {address}
              </p>
            )}
            {error?.field === 'address' && (
              <p id={`${id}-address-error`} role="alert" className="text-sm text-destructive">
                {error.text}
              </p>
            )}
          </div>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${id}-recovery`}>Their current email</Label>
            <Input
              id={`${id}-recovery`}
              type="email"
              required
              value={recovery}
              aria-invalid={error?.field === 'recovery'}
              aria-describedby={error?.field === 'recovery' ? `${id}-recovery-error` : undefined}
              onChange={(event) => setRecovery(event.target.value)}
            />
            {error?.field === 'recovery' && (
              <p id={`${id}-recovery-error`} role="alert" className="text-sm text-destructive">
                {error.text}
              </p>
            )}
          </div>
          <Button type="submit" disabled={busy} className="self-start">
            Send invitation
          </Button>
        </form>
      </fieldset>

      {loadError !== null && <Notice tone="danger">{loadError}</Notice>}

      {!unsupported && invitations === null && loadError === null && (
        <div className="flex max-w-2xl flex-col gap-1.5" role="status">
          <span className="sr-only">Loading invitations…</span>
          {Array.from({ length: 2 }).map((_, i) => (
            <Skeleton key={i} className="h-12 w-full" />
          ))}
        </div>
      )}

      {invitations !== null && invitations.length > 0 && (
        <ul className="flex max-w-2xl flex-col gap-1">
          {invitations.map((invitation) => (
            <li key={invitation.id} className="flex flex-col gap-2 rounded-lg border p-3 text-sm sm:flex-row sm:items-center sm:gap-3">
              <span className="flex min-w-0 flex-1 flex-col">
                <span className="break-words">{invitation.address}</span>
                <span className="text-xs break-words text-muted-foreground">
                  {invitation.recoveryAddress} · {stateLabel[invitation.state]}
                  {invitation.state === 'pending' && ` until ${formatFullDate(invitation.expiresAt)}`}
                </span>
              </span>
              {invitation.state !== 'accepted' && (
                <span className="flex gap-2">
                  <Button type="button" variant="outline" size="sm" onClick={() => void act(invitation, 'resend')}>
                    Resend
                  </Button>
                  <Button type="button" variant="outline" size="sm" onClick={() => void act(invitation, 'cancel')}>
                    Cancel
                  </Button>
                </span>
              )}
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}
