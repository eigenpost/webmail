/**
 * A domain's Mailboxes page: its mailboxes and the invitations still waiting for
 * one, as one table. A mailbox is made with a password, or by an invitation mailed to the person's
 * current address. Its address opens its page; "Quick look" in its ⋯ opens a panel (`?mailbox=`) with how
 * it stands and the everyday actions. Ticked
 * mailboxes can be turned off or on together. Anything that stops mail asks first; deleting asks for
 * the address typed.
 */
import { useCallback, useId, useMemo, useState, type FormEvent } from 'react'
import { Link, Navigate, useNavigate, useSearchParams } from 'react-router'
import { PlusIcon } from 'lucide-react'
import {
  ApiError,
  addMailbox, addSystemMailbox,
  cancelInvitation,
  inviteMailbox,
  listInvitations,
  listMailboxes,
  resendInvitation,
  setMailboxDisabled,
  type Invitation,
} from '@eigenpost/api'
import type { AdminMailbox } from '@eigenpost/api/types'
import { Button } from '@eigenpost/ui/components/button'
import { Checkbox } from '@eigenpost/ui/components/checkbox'
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@eigenpost/ui/components/dialog'
import { DropdownMenuItem, DropdownMenuSeparator } from '@eigenpost/ui/components/dropdown-menu'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { cn } from '@eigenpost/ui/lib/utils'
import { MailboxBadges, MailboxDialogs } from '@/sections/mailbox-actions'
import { useTurnOn, type MailboxAction } from '@/sections/mailbox-state'
import {
  AdminListSkeleton,
  AdminLoadError,
  CancelButton,
  ConfirmDialog,
  EmptyLine,
  Page,
  PageHeader,
  Segmented,
  StatusBadge,
} from '@/sections/admin-shared'
import { BulkBar, DataCell, DataRow, DataTable, Pager, RowMenu, SearchField, SelectAll, UnavailableItem } from '@/data-table'
import { matches, usePaged, useSelection } from '@/list-state'
import { adminErrorText, isNoServer, useAdminLoad } from '@/use-admin'
import { mailboxPath, useDomains, useRouteDomain } from '@/domains-state'
import { useOfflineReason } from '@/offline'
import { formatDay } from '@/format'
import { useT } from '@/i18n'

// A dot-atom local part: the characters an address may carry unquoted, dots only between them.
const LOCAL_PART = /^[A-Za-z0-9!#$%&'*+/=?^_`{|}~-]+(\.[A-Za-z0-9!#$%&'*+/=?^_`{|}~-]+)*$/

function validLocalPart(name: string): boolean {
  return name.length <= 64 && LOCAL_PART.test(name)
}

type Show = 'all' | 'active' | 'off' | 'invited'
const SHOWS: readonly Show[] = ['all', 'active', 'off', 'invited']

type Row = { kind: 'mailbox'; mailbox: AdminMailbox } | { kind: 'invitation'; invitation: Invitation }

const COLUMNS = '@3xl:grid-cols-[1.25rem_minmax(0,2fr)_8rem_minmax(0,1.5fr)_2.25rem]'

/** The invitations for mailboxes in `domain` not yet taken up, and whether it can invite at all. */
function useInvitations(domain: string | null) {
  const load = useCallback(() => listInvitations(), [])
  const { data, error, reload } = useAdminLoad(load)
  const unsupported = (error instanceof ApiError && error.code === 'unsupported') || (data !== null && domain !== null && !data.domains.includes(domain))
  const open = (data?.invitations ?? []).filter((item) => item.state !== 'accepted' && domain !== null && item.address.endsWith(`@${domain}`))
  return { invitations: open, unsupported, error: unsupported ? null : error, reload }
}

export function MailboxesSection() {
  const t = useT()
  const domain = useRouteDomain()
  const domains = useDomains()
  const [params, setParams] = useSearchParams()
  const show: Show = SHOWS.find((item) => item === params.get('show')) ?? 'all'
  // Links from before mailboxes had their own page opened a panel with ?mailbox=; they now go to the page.
  const old = params.get('mailbox')
  const [search, setSearch] = useState('')
  // Another page can send someone here to make a system mailbox: ?new=system opens the dialog on that choice.
  const [adding, setAdding] = useState(() => params.get('new') === 'system')
  const [addAs, setAddAs] = useState<SetUp>(() => (params.get('new') === 'system' ? 'system' : 'password'))
  const [action, setAction] = useState<MailboxAction | null>(null)
  const offlineReason = useOfflineReason()
  const notify = useNotify()

  const load = useCallback(() => listMailboxes(domain ?? ''), [domain])
  const mailboxes = useAdminLoad(domain ? load : null)
  const invites = useInvitations(domain)

  const error = mailboxes.error
  const noServer = isNoServer(error)

  const rows: Row[] = useMemo(() => {
    const list: Row[] = []
    if (show !== 'invited') {
      for (const mailbox of mailboxes.data ?? []) {
        if (show === 'active' && mailbox.disabled) continue
        if (show === 'off' && !mailbox.disabled) continue
        if (matches(search, mailbox.address, ...mailbox.addresses)) list.push({ kind: 'mailbox', mailbox })
      }
    }
    if (show === 'all' || show === 'invited') {
      for (const invitation of invites.invitations) {
        if (matches(search, invitation.address, invitation.recoveryAddress)) list.push({ kind: 'invitation', invitation })
      }
    }
    return list
  }, [mailboxes.data, invites.invitations, search, show])

  const { page, pager } = usePaged(rows, `${domain}|${show}|${search}`)
  const pageIds = page.flatMap((row) => (row.kind === 'mailbox' ? [row.mailbox.address] : []))
  const selection = useSelection(rows.flatMap((row) => (row.kind === 'mailbox' ? [row.mailbox.address] : [])))
  const selected = [...selection.selected]

  function setParam(key: string, value: string | null) {
    setParams((previous) => {
      const next = new URLSearchParams(previous)
      if (value === null) next.delete(key)
      else next.set(key, value)
      return next
    })
  }

  function reloadAll() {
    mailboxes.reload()
    invites.reload()
    domains.reload()
  }

  async function turnOnMany(addresses: string[]) {
    const startedAt = Date.now()
    const results = await Promise.allSettled(addresses.map((address) => setMailboxDisabled(address, false)))
    reportMany(results, startedAt)
    selection.clear()
    reloadAll()
  }

  function reportMany(results: PromiseSettledResult<unknown>[], startedAt: number) {
    const failed = results.filter((result) => result.status === 'rejected')
    for (const result of failed) console.warn('Changing a mailbox failed', result.reason)
    if (failed.length > 0) notify({ tone: 'danger', text: t('admin.mailboxes.someFailed', { count: failed.length }), startedAt })
  }

  const counts = {
    all: (mailboxes.data?.length ?? 0) + invites.invitations.length,
    active: (mailboxes.data ?? []).filter((mailbox) => !mailbox.disabled).length,
    off: (mailboxes.data ?? []).filter((mailbox) => mailbox.disabled).length,
    invited: invites.invitations.length,
  }

  if (old !== null) return <Navigate to={mailboxPath(old)} replace />

  return (
    <Page width="wide">
      <PageHeader title={t('admin.section.mailboxes')} lead={t('admin.mailboxes.lead')} count={mailboxes.data?.length}>
        {domain !== null && !noServer && (
          <UnavailableIf reason={offlineReason}>
            <Button
              type="button"
              onClick={() => {
                setAddAs('password')
                setAdding(true)
              }}
            >
              <PlusIcon data-icon="inline-start" />
              {t('admin.mailboxes.new')}
            </Button>
          </UnavailableIf>
        )}
      </PageHeader>

      {error !== null && (
        <AdminLoadError
          error={error}
          fallback="admin.mailboxes.loadFailed"
          onRetry={mailboxes.reload}
        />
      )}
      {invites.error !== null && <AdminLoadError error={invites.error} fallback="admin.invitations.loadFailed" onRetry={invites.reload} />}
      {error === null && domain !== null && mailboxes.data === null && <AdminListSkeleton />}

      {mailboxes.data !== null && (
        <div className="flex flex-col gap-3">
          <div className="flex flex-wrap items-center gap-2">
            <SearchField label={t('admin.mailboxes.search')} value={search} onChange={setSearch} />
            <Segmented
              label={t('admin.show')}
              value={show}
              options={SHOWS.map((value) => ({ value, label: t(`admin.mailboxes.show.${value}`, { count: counts[value] }) }))}
              onChange={(value) => setParam('show', value === 'all' ? null : value)}
            />
          </div>

          <BulkBar count={selected.length} onClear={selection.clear}>
            <UnavailableIf reason={offlineReason}>
              <Button type="button" variant="outline" size="sm" onClick={() => setAction({ kind: 'turnOffMany', addresses: selected })}>
                {t('admin.turnOffEllipsis')}
              </Button>
            </UnavailableIf>
            <UnavailableIf reason={offlineReason}>
              <Button type="button" variant="outline" size="sm" onClick={() => void turnOnMany(selected)}>
                {t('admin.turnOn')}
              </Button>
            </UnavailableIf>
          </BulkBar>

          {rows.length === 0 ? (
            <EmptyLine>{search ? t('admin.noMatch') : show === 'invited' ? t('admin.invitations.none') : t('admin.mailboxes.none')}</EmptyLine>
          ) : (
            <DataTable
              label={t('admin.section.mailboxes')}
              columns={COLUMNS}
              heads={[
                <SelectAll key="select" ids={pageIds} selected={selection.selected} onChange={selection.setAll} />,
                t('admin.address'),
                t('admin.status'),
                t('admin.extra.title'),
                <span key="actions" className="sr-only">{t('admin.actions')}</span>,
              ]}
            >
              {page.map((row) =>
                row.kind === 'mailbox' ? (
                  <MailboxRow
                    key={row.mailbox.address}
                    mailbox={row.mailbox}
                    selected={selection.selected.has(row.mailbox.address)}
                    onSelect={(on) => selection.toggle(row.mailbox.address, on)}
                    onAct={setAction}
                    onChanged={reloadAll}
                  />
                ) : (
                  <InvitationRow key={row.invitation.id} invitation={row.invitation} onChanged={invites.reload} />
                ),
              )}
            </DataTable>
          )}
          <Pager state={pager} />
        </div>
      )}

      {domain !== null && (
        <AddMailboxDialog
          key={addAs}
          open={adding}
          setUpFirst={addAs}
          domain={domain}
          invitationsReason={invites.unsupported ? t('admin.invitations.unsupported') : undefined}
          onClose={() => {
            setAdding(false)
            if (params.has('new')) {
              const next = new URLSearchParams(params)
              next.delete('new')
              setParams(next, { replace: true })
            }
          }}
          onAdded={reloadAll}
        />
      )}
      <MailboxDialogs
        action={action}
        onClose={() => setAction(null)}
        onDone={() => {
          selection.clear()
          reloadAll()
        }}
        reportMany={reportMany}
      />
    </Page>
  )
}

function MailboxRow({
  mailbox,
  selected,
  onSelect,
  onAct,
  onChanged,
}: {
  mailbox: AdminMailbox
  selected: boolean
  onSelect: (on: boolean) => void
  onAct: (action: MailboxAction) => void
  onChanged: () => void
}) {
  const t = useT()
  const turnOn = useTurnOn(onChanged)

  return (
    <DataRow columns={COLUMNS} selected={selected}>
      <DataCell kind="select">
        <Checkbox aria-label={t('admin.selectRow', { name: mailbox.address })} checked={selected} onCheckedChange={(on) => onSelect(on)} />
      </DataCell>
      <DataCell kind="main">
        <Link
          to={mailboxPath(mailbox.address)}
          className={cn(
            'inline-flex min-h-6 max-w-full items-center rounded-sm font-medium break-all underline-offset-4 outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring pointer-coarse:min-h-11',
            mailbox.disabled && 'text-muted-foreground',
          )}
        >
          {mailbox.address}
        </Link>
      </DataCell>
      <DataCell label={t('admin.status')}>
        <span className="flex flex-wrap gap-1.5">
          <MailboxBadges mailbox={mailbox} />
        </span>
      </DataCell>
      <DataCell label={t('admin.extra.title')}>
        {mailbox.addresses.length === 0 ? (
          <span className="text-muted-foreground">–</span>
        ) : (
          <span className="block break-all text-muted-foreground" title={mailbox.addresses.join('\n')}>
            {mailbox.addresses.join(', ')}
          </span>
        )}
      </DataCell>
      <DataCell kind="actions">
        <RowMenu label={t('admin.actionsFor', { name: mailbox.address })}>
          <DropdownMenuItem render={<Link to={mailboxPath(mailbox.address)} />}>{t('admin.open')}</DropdownMenuItem>
          <DropdownMenuSeparator />
          {mailbox.system ? (
            <UnavailableItem reason={t('admin.mailboxes.linkSystem')}>{t('admin.mailboxes.resetPassword')}</UnavailableItem>
          ) : (
            <DropdownMenuItem onClick={() => onAct({ kind: 'reset', mailbox })}>{t('admin.mailboxes.resetPassword')}</DropdownMenuItem>
          )}
          {mailbox.disabled ? (
            <DropdownMenuItem onClick={() => void turnOn(mailbox.address)}>{t('admin.turnOn')}</DropdownMenuItem>
          ) : (
            <DropdownMenuItem onClick={() => onAct({ kind: 'turnOff', mailbox })}>{t('admin.turnOffEllipsis')}</DropdownMenuItem>
          )}
          <DropdownMenuSeparator />
          <DropdownMenuItem variant="destructive" onClick={() => onAct({ kind: 'delete', mailbox })}>
            {t('admin.deleteEllipsis')}
          </DropdownMenuItem>
        </RowMenu>
      </DataCell>
    </DataRow>
  )
}

function InvitationRow({ invitation, onChanged }: { invitation: Invitation; onChanged: () => void }) {
  const t = useT()
  const notify = useNotify()
  const [confirming, setConfirming] = useState(false)
  const expired = invitation.state === 'expired'

  async function resend() {
    const startedAt = Date.now()
    try {
      await resendInvitation(invitation.id)
      notify({ tone: 'success', text: t('admin.invitations.resent', { address: invitation.recoveryAddress }), startedAt })
      onChanged()
    } catch (err) {
      notify({ tone: 'danger', text: adminErrorText(err, 'admin.invitations.updateFailed'), startedAt })
    }
  }

  return (
    <DataRow columns={COLUMNS}>
      <DataCell kind="select">
        <span className="block size-4" />
      </DataCell>
      <DataCell kind="main">
        <span className="flex flex-col">
          <span className="font-medium break-all text-muted-foreground">{invitation.address}</span>
          <span className="text-xs break-all text-muted-foreground">
            {expired
              ? t('admin.invitations.sentTo', { address: invitation.recoveryAddress })
              : t('admin.invitations.sentToUntil', { address: invitation.recoveryAddress, date: formatDay(invitation.expiresAt) })}
          </span>
        </span>
      </DataCell>
      <DataCell label={t('admin.status')}>
        {expired ? (
          <StatusBadge tone="warning">{t('admin.invitations.state.expired')}</StatusBadge>
        ) : (
          <StatusBadge tone="neutral">{t('admin.invitations.state.pending')}</StatusBadge>
        )}
      </DataCell>
      <DataCell label={t('admin.extra.title')}>
        <span className="text-muted-foreground">–</span>
      </DataCell>
      <DataCell kind="actions">
        <RowMenu label={t('admin.actionsFor', { name: invitation.address })}>
          <DropdownMenuItem onClick={() => void resend()}>{t('admin.invitations.resend')}</DropdownMenuItem>
          <DropdownMenuSeparator />
          <DropdownMenuItem variant="destructive" onClick={() => setConfirming(true)}>
            {expired ? t('admin.removeEllipsis') : t('admin.invitations.withdrawEllipsis')}
          </DropdownMenuItem>
        </RowMenu>
        <ConfirmDialog
          open={confirming}
          title={expired ? t('admin.invitations.removeTitle', { address: invitation.address }) : t('admin.invitations.withdrawTitle', { address: invitation.address })}
          body={expired ? undefined : t('admin.invitations.withdrawWarning')}
          confirm={expired ? t('admin.remove') : t('admin.invitations.withdraw')}
          failed="admin.invitations.updateFailed"
          onConfirm={async () => {
            await cancelInvitation(invitation.id)
            onChanged()
          }}
          onClose={() => setConfirming(false)}
        />
      </DataCell>
    </DataRow>
  )
}

type SetUp = 'password' | 'invitation' | 'system'

function AddMailboxDialog({
  open,
  setUpFirst,
  domain,
  invitationsReason,
  onClose,
  onAdded,
}: {
  open: boolean
  domain: string
  /** The way of setting it up chosen when it opens. */
  setUpFirst: SetUp
  /** Why a mailbox can't be made by invitation here; undefined when it can. */
  invitationsReason: string | undefined
  onClose: () => void
  onAdded: () => void
}) {
  const t = useT()
  const id = useId()
  const notify = useNotify()
  const navigate = useNavigate()
  const [name, setName] = useState('')
  const [setUp, setSetUp] = useState<SetUp>(setUpFirst)
  const [password, setPassword] = useState('')
  const [invite, setInvite] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<{ field: 'address' | 'secret'; text: string } | null>(null)
  const trimmedName = name.trim()

  function reset() {
    setName('')
    setPassword('')
    setInvite('')
    setError(null)
  }

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const startedAt = Date.now()
    if (!validLocalPart(trimmedName)) {
      setError({ field: 'address', text: t('admin.invitations.invalidName') })
      return
    }
    const address = `${trimmedName}@${domain}`
    setError(null)
    setBusy(true)
    try {
      if (setUp === 'system') {
        await addSystemMailbox(address)
        reset()
        onClose()
        onAdded()
        // Its send keys are made on its page, and it can't send until one is.
        void navigate(mailboxPath(address, 'access'))
        return
      }
      if (setUp === 'password') {
        await addMailbox(address, password)
      } else {
        await inviteMailbox(address, invite.trim())
        notify({ tone: 'success', text: t('admin.invitations.sent', { address: invite.trim() }), startedAt })
      }
      reset()
      onClose()
      onAdded()
    } catch (err) {
      const code = err instanceof ApiError ? err.code : undefined
      const text = code === 'not_supported' ? t('admin.system.notSupported') : adminErrorText(err, 'admin.mailboxes.addFailed')
      if (code === 'invalid_password' || code === 'password_rejected' || code === 'invalid_address') setError({ field: 'secret', text })
      else setError({ field: 'address', text })
    } finally {
      setBusy(false)
    }
  }

  const choices: Array<{ value: SetUp; label: string }> = [
    { value: 'password', label: t('admin.mailboxes.byPassword') },
    { value: 'invitation', label: t('admin.mailboxes.byInvitation') },
    { value: 'system', label: t('admin.mailboxes.bySystem') },
  ]
  const invitation = setUp === 'invitation' && invitationsReason === undefined

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next && !busy) {
          setError(null)
          onClose()
        }
      }}
    >
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>{t('admin.mailboxes.newTitle')}</DialogTitle>
        </DialogHeader>
        <form id={`${id}-form`} className="flex flex-col gap-4" onSubmit={(event) => void handleSubmit(event)}>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${id}-name`}>{t('admin.address')}</Label>
            <div className="flex flex-wrap items-center gap-x-1.5 gap-y-1">
              <Input
                id={`${id}-name`}
                required
                autoFocus
                autoComplete="off"
                spellCheck={false}
                className="min-w-32 flex-1"
                value={name}
                disabled={busy}
                aria-invalid={error?.field === 'address'}
                aria-describedby={error?.field === 'address' ? `${id}-address-error` : undefined}
                onChange={(event) => setName(event.target.value)}
              />
              <span className="text-sm break-all text-muted-foreground">@{domain}</span>
            </div>
            {error?.field === 'address' && (
              <p id={`${id}-address-error`} role="alert" className="text-sm text-destructive">
                {error.text}
              </p>
            )}
          </div>

          <div className="flex flex-col gap-1.5">
            <span id={`${id}-set-up`} className="text-sm font-medium">
              {t('admin.mailboxes.setUpBy')}
            </span>
            <div role="radiogroup" aria-labelledby={`${id}-set-up`} className="inline-flex w-fit gap-0.5 rounded-lg bg-muted p-0.5">
              {choices.map((choice) => {
                const unavailable = choice.value === 'invitation' ? invitationsReason : undefined
                const checked = setUp === choice.value
                return (
                  <UnavailableIf key={choice.value} reason={unavailable}>
                    <Button
                      type="button"
                      size="sm"
                      variant="ghost"
                      role="radio"
                      aria-checked={checked}
                      className={cn(
                        'text-muted-foreground hover:text-foreground',
                        checked && 'bg-background text-foreground shadow-sm ring-1 ring-foreground/10 hover:bg-background dark:bg-foreground/15 dark:hover:bg-foreground/15',
                      )}
                      onClick={() => {
                        setSetUp(choice.value)
                        setError(null)
                      }}
                    >
                      {choice.label}
                    </Button>
                  </UnavailableIf>
                )
              })}
            </div>
            {invitationsReason !== undefined && <p className="text-xs text-muted-foreground">{invitationsReason}</p>}
          </div>

          {setUp === 'system' ? (
            <p className="text-sm text-muted-foreground">{t('admin.system.meaning')}</p>
          ) : invitation ? (
            <div className="flex flex-col gap-1.5">
              <Label htmlFor={`${id}-invite`}>{t('admin.invitations.currentEmail')}</Label>
              <Input
                id={`${id}-invite`}
                type="email"
                required
                value={invite}
                disabled={busy}
                aria-invalid={error?.field === 'secret'}
                aria-describedby={error?.field === 'secret' ? `${id}-secret-error` : undefined}
                onChange={(event) => setInvite(event.target.value)}
              />
            </div>
          ) : (
            <div className="flex flex-col gap-1.5">
              <Label htmlFor={`${id}-password`}>{t('admin.password')}</Label>
              <Input
                id={`${id}-password`}
                type="password"
                required
                autoComplete="new-password"
                value={password}
                disabled={busy}
                aria-invalid={error?.field === 'secret'}
                aria-describedby={error?.field === 'secret' ? `${id}-secret-error` : undefined}
                onChange={(event) => setPassword(event.target.value)}
              />
            </div>
          )}
          {error?.field === 'secret' && (
            <p id={`${id}-secret-error`} role="alert" className="-mt-2.5 text-sm text-destructive">
              {error.text}
            </p>
          )}
        </form>
        <DialogFooter>
          <CancelButton disabled={busy} />
          <Button type="submit" form={`${id}-form`} disabled={busy}>
            {invitation ? t('admin.invitations.send') : t('admin.mailboxes.add')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
