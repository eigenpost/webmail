/**
 * A domain's System addresses page: who its postmaster and abuse deliver to, and whether its noreply, which
 * Eigenpost's own mail about the domain comes from, can send. "Set up" makes the missing ones of every domain.
 */
import { useCallback, useId, useState, type FormEvent } from 'react'
import { ApiError, listMailboxes, listSystemAddresses, setSystemAddress, setUpSystemAddresses } from '@eigenpost/api'
import type { AdminMailbox, SystemAddress, SystemAddressKind } from '@eigenpost/api/types'
import { Button } from '@eigenpost/ui/components/button'
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@eigenpost/ui/components/dialog'
import { DropdownMenuItem } from '@eigenpost/ui/components/dropdown-menu'
import { Notice } from '@eigenpost/ui/components/notice'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { AdminListSkeleton, AdminLoadError, CancelButton, Page, PageHeader, StatusBadge } from '@/sections/admin-shared'
import { MemberEntries } from '@/sections/addresses-section'
import { DataCell, DataRow, DataTable, RowMenu } from '@/data-table'
import { mailChangeErrorText, useAdminLoad } from '@/use-admin'
import { useRouteDomain } from '@/domains-state'
import { useOfflineReason } from '@/offline'
import { useT, type TranslationKey } from '@/i18n'

const COLUMNS = '@3xl:grid-cols-[minmax(0,1.4fr)_minmax(0,2fr)_9rem_2.25rem]'

const USES: Record<SystemAddressKind, TranslationKey> = {
  postmaster: 'admin.systemAddresses.postmaster',
  abuse: 'admin.systemAddresses.abuse',
  noreply: 'admin.systemAddresses.noreply',
}

const PROBLEMS: Record<Exclude<SystemAddress['problem'], ''>, TranslationKey> = {
  no_key: 'admin.systemAddresses.problem.noKey',
  refused: 'admin.systemAddresses.problem.refused',
  dns: 'admin.systemAddresses.problem.dns',
}

export function SystemAddressesSection() {
  const t = useT()
  const notify = useNotify()
  const domain = useRouteDomain()
  const offlineReason = useOfflineReason()
  const load = useCallback(() => listSystemAddresses(domain ?? ''), [domain])
  const { data, error, reload } = useAdminLoad(domain ? load : null)
  const [editing, setEditing] = useState<SystemAddress | null>(null)
  const [settingUp, setSettingUp] = useState(false)
  const [setUpError, setSetUpError] = useState<string | null>(null)
  const missing = data?.some((item) => item.state === 'missing') === true

  async function setUp() {
    const startedAt = Date.now()
    setSettingUp(true)
    setSetUpError(null)
    try {
      const { failed } = await setUpSystemAddresses()
      if (failed.length > 0) setSetUpError(t('admin.systemAddresses.setUpFailedFor', { domains: failed.join(', ') }))
      else notify({ tone: 'success', text: t('admin.systemAddresses.setUpDone'), startedAt })
      reload()
    } catch (err) {
      const elsewhere = err instanceof ApiError && err.code === 'no_mailbox_here'
      setSetUpError(elsewhere ? t('admin.systemAddresses.noMailboxHere') : mailChangeErrorText(err, 'admin.systemAddresses.setUpFailed'))
    } finally {
      setSettingUp(false)
    }
  }

  return (
    <Page width="wide">
      <PageHeader title={t('admin.systemAddresses.title')} lead={t('admin.systemAddresses.lead')}>
        {missing && (
          <UnavailableIf reason={offlineReason}>
            <Button type="button" disabled={settingUp} onClick={() => void setUp()}>
              {t('admin.systemAddresses.setUp')}
            </Button>
          </UnavailableIf>
        )}
      </PageHeader>
      {setUpError !== null && <Notice tone="danger">{setUpError}</Notice>}
      {error !== null && <AdminLoadError error={error} fallback="admin.systemAddresses.loadFailed" onRetry={reload} />}
      {data === null && error === null && <AdminListSkeleton rows={3} />}
      {data !== null && (
        <DataTable
          label={t('admin.systemAddresses.title')}
          columns={COLUMNS}
          heads={[
            t('admin.address'),
            t('admin.systemAddresses.deliverTo'),
            t('admin.systemAddresses.state'),
            <span key="actions" className="sr-only">{t('admin.actions')}</span>,
          ]}
        >
          {data.map((item) => (
            <DataRow key={item.kind} columns={COLUMNS}>
              <DataCell kind="main">
                <span className="flex min-w-0 flex-col">
                  <span className="font-medium break-all">{item.address}</span>
                  <span className="text-muted-foreground">{t(USES[item.kind])}</span>
                </span>
              </DataCell>
              <DataCell label={t('admin.systemAddresses.deliverTo')}>
                <span className="break-all text-muted-foreground">{item.kind === 'noreply' ? t('admin.systemAddresses.sendsOnly') : item.deliverTo.join(', ')}</span>
              </DataCell>
              <DataCell label={t('admin.systemAddresses.state')}>
                <State item={item} />
              </DataCell>
              <DataCell kind="actions">
                {item.kind !== 'noreply' && (
                  <RowMenu label={t('admin.actionsFor', { name: item.address })}>
                    <UnavailableIf reason={offlineReason ?? (item.state === 'in_use' ? t('admin.systemAddresses.inUse') : undefined)}>
                      <DropdownMenuItem disabled={item.state === 'in_use'} onClick={() => setEditing(item)}>
                        {t('admin.editEllipsis')}
                      </DropdownMenuItem>
                    </UnavailableIf>
                  </RowMenu>
                )}
              </DataCell>
            </DataRow>
          ))}
        </DataTable>
      )}
      {domain !== null && <DeliverToDialog domain={domain} address={editing} onClose={() => setEditing(null)} onSaved={reload} />}
    </Page>
  )
}

function State({ item }: { item: SystemAddress }) {
  const t = useT()
  if (item.state === 'missing') return <StatusBadge tone="warning">{t('admin.providers.notSetUp')}</StatusBadge>
  if (item.state === 'in_use') return <StatusBadge tone="neutral">{t('admin.systemAddresses.inUse')}</StatusBadge>
  if (item.problem !== '') {
    return (
      <span className="flex flex-col items-start gap-1">
        <StatusBadge tone="bad">{t('admin.systemAddresses.cantSend')}</StatusBadge>
        <span className="text-muted-foreground">
          {t(PROBLEMS[item.problem])}
        </span>
      </span>
    )
  }
  return <StatusBadge tone="good">{t('admin.systemAddresses.ready')}</StatusBadge>
}

const NO_MAILBOXES: readonly AdminMailbox[] = []

function DeliverToDialog({
  domain,
  address,
  onClose,
  onSaved,
}: {
  domain: string
  address: SystemAddress | null
  onClose: () => void
  onSaved: () => void
}) {
  const t = useT()
  const id = useId()
  const loadMailboxes = useCallback(() => listMailboxes(domain), [domain])
  const mailboxes = useAdminLoad(address !== null ? loadMailboxes : null)
  const [members, setMembers] = useState<string[]>([])
  const [draft, setDraft] = useState('')
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<string | null>(null)
  // The last one opened keeps showing while the dialog closes.
  const [kept, setKept] = useState(address)
  if (address !== null && address !== kept) {
    setKept(address)
    setMembers(address.deliverTo)
    setDraft('')
    setError(null)
  }

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (address === null) return
    if (draft.trim() !== '') {
      setError(t('admin.access.entryPending'))
      return
    }
    if (members.length === 0) {
      setError(t('admin.systemAddresses.mailboxNeeded'))
      return
    }
    setPending(true)
    setError(null)
    try {
      await setSystemAddress(domain, address.kind, members)
      onClose()
      onSaved()
    } catch (err) {
      setError(mailChangeErrorText(err, 'admin.systemAddresses.saveFailed'))
    } finally {
      setPending(false)
    }
  }

  return (
    <Dialog
      open={address !== null}
      onOpenChange={(open) => {
        if (!open && !pending) onClose()
      }}
    >
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle className="break-all">{kept?.address}</DialogTitle>
        </DialogHeader>
        <form id={`${id}-form`} onSubmit={(event) => void handleSubmit(event)}>
          <MemberEntries
            title={t('admin.systemAddresses.deliverTo')}
            domain={domain}
            mailboxes={mailboxes.data ?? NO_MAILBOXES}
            members={members}
            draft={draft}
            disabled={pending}
            onDraft={setDraft}
            error={error}
            onChange={(next) => {
              setMembers(next)
              setError(null)
            }}
          />
        </form>
        <DialogFooter>
          <CancelButton disabled={pending} />
          <Button type="submit" form={`${id}-form`} disabled={pending}>
            {t('admin.save')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
