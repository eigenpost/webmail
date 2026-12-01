/**
 * The admin app's Domains page. With All domains in the top bar: the mail server's domains as a table,
 * shown at once from the last known DNS check, each row's state filling in when it was never checked
 * or is out of date. With a domain chosen: that domain's page, its health first (what to fix, with the
 * records to set), then its catch-all and the settings a mail app needs; turning it off and deleting it
 * are in its menu. A domain just added that a `servers` entry still sends to another server says so on its
 * page, with the command that removes the entry; the server answers that only when the domain is added.
 */
import { useCallback, useEffect, useId, useState, type FormEvent } from 'react'
import { Link } from 'react-router'
import { ArrowLeftIcon, PlusIcon, RefreshCwIcon } from 'lucide-react'
import {
  addDomain,
  getClientSettings,
  listMailboxes,
  removeDomain,
  setCatchAll,
  setDomainDisabled,
} from '@imapio/api'
import type { AddedDomain, AdminDomain, ClientEndpoint } from '@imapio/api/types'
import { Button } from '@imapio/ui/components/button'
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@imapio/ui/components/dialog'
import { DropdownMenuItem, DropdownMenuSeparator } from '@imapio/ui/components/dropdown-menu'
import { Input } from '@imapio/ui/components/input'
import { Label } from '@imapio/ui/components/label'
import { Notice } from '@imapio/ui/components/notice'
import { Skeleton } from '@imapio/ui/components/skeleton'
import { UnavailableIf } from '@imapio/ui/components/unavailable'
import { useNotify } from '@imapio/ui/lib/notify'
import { cn } from '@imapio/ui/lib/utils'
import { formatFullDate, formatMessageDate } from '@imapio/i18n/format-date'
import {
  AdminListSkeleton,
  AdminLoadError,
  CancelButton,
  ConfirmDialog,
  CopyButton,
  EmptyLine,
  Page,
  PageHeader,
  SearchableSelect,
  SectionHeading,
  StatusBadge,
  TypeToConfirmDialog,
} from '@/sections/admin-shared'
import { DataCell, DataRow, DataTable, Pager, RowMenu, SearchField, UnavailableItem } from '@/data-table'
import { matches, usePaged } from '@/list-state'
import { DomainHealth } from '@/sections/domain-health'
import { domainStatus, lastResult, useDomainChecks, type CheckState } from '@/sections/domain-checks'
import { adminErrorText, isNoServer, useAdminLoad } from '@/use-admin'
import { useDomains, useScope } from '@/scope-state'
import { useOfflineReason } from '@/offline'
import { formatCount } from '@/format'
import { useT } from '@/i18n'

type Pending = { kind: 'turnOff' | 'delete'; domain: AdminDomain } | null

export function DomainsSection() {
  const domains = useDomains()
  const { domain } = useScope()
  const checks = useDomainChecks(domains.data)
  const [pending, setPending] = useState<Pending>(null)
  // Domains added here whose mail and sign-ins still go to another server.
  const [routedElsewhere, setRoutedElsewhere] = useState<ReadonlySet<string>>(() => new Set())
  const open = domain === null ? undefined : domains.data?.find((item) => item.domain === domain)

  return (
    <>
      {open === undefined ? (
        <DomainList
          checks={checks.states}
          onAct={setPending}
          onAdded={(added) => {
            if (added.routedElsewhere) setRoutedElsewhere((previous) => new Set(previous).add(added.domain))
          }}
        />
      ) : (
        <DomainPage
          key={open.domain}
          domain={open}
          state={checks.states[open.domain]}
          routedElsewhere={routedElsewhere.has(open.domain)}
          onOpen={checks.ensure}
          onRecheck={checks.recheck}
          onAct={setPending}
        />
      )}
      <DomainDialogs pending={pending} onClose={() => setPending(null)} />
    </>
  )
}

const COLUMNS = '@3xl:grid-cols-[minmax(0,2fr)_9rem_7rem_minmax(0,1.5fr)_2.25rem]'

function DomainList({
  checks,
  onAct,
  onAdded,
}: {
  checks: Record<string, CheckState>
  onAct: (pending: Pending) => void
  onAdded: (added: AddedDomain) => void
}) {
  const t = useT()
  const { data, error, reload } = useDomains()
  const { setDomain } = useScope()
  const [search, setSearch] = useState('')
  const [adding, setAdding] = useState(false)
  const offlineReason = useOfflineReason()
  const noServer = isNoServer(error)
  const rows = (data ?? []).filter((item) => matches(search, item.domain, item.catchAll))
  const { page, pager } = usePaged(rows, search)

  return (
    <Page width="wide">
      <PageHeader title={t('admin.section.domains')} count={data?.length}>
        {!noServer && (
          <UnavailableIf reason={offlineReason}>
            <Button type="button" onClick={() => setAdding(true)}>
              <PlusIcon data-icon="inline-start" />
              {t('admin.domains.add')}
            </Button>
          </UnavailableIf>
        )}
      </PageHeader>

      {error !== null && <AdminLoadError error={error} fallback="admin.domains.loadFailed" onRetry={reload} />}
      {data === null && error === null && <AdminListSkeleton />}
      {data !== null && data.length === 0 && <EmptyLine>{t('admin.domains.none')}</EmptyLine>}

      {data !== null && data.length > 0 && (
        <div className="flex flex-col gap-3">
          <SearchField label={t('admin.domains.search')} value={search} onChange={setSearch} />
          {rows.length === 0 ? (
            <EmptyLine>{t('admin.noMatch')}</EmptyLine>
          ) : (
            <DataTable
              label={t('admin.section.domains')}
              columns={COLUMNS}
              heads={[t('admin.domain'), t('admin.domains.status'), t('admin.section.mailboxes'), t('admin.domains.catchAll'), <span key="actions" className="sr-only">{t('admin.actions')}</span>]}
            >
              {page.map((item) => {
                const status = domainStatus(item, checks[item.domain], t)
                return (
                  <DataRow key={item.domain} columns={COLUMNS}>
                    <DataCell kind="main">
                      <Link
                        to={`/domains?domain=${encodeURIComponent(item.domain)}`}
                        className={cn(
                          'inline-flex min-h-6 max-w-full items-center rounded-sm font-medium break-all underline-offset-4 outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring pointer-coarse:min-h-11',
                          item.disabled && 'text-muted-foreground',
                        )}
                      >
                        {item.domain}
                      </Link>
                    </DataCell>
                    <DataCell label={t('admin.domains.status')}>
                      <span role={status.tone === 'neutral' && !item.disabled ? 'status' : undefined}>
                        <StatusBadge tone={status.tone}>{status.text}</StatusBadge>
                      </span>
                    </DataCell>
                    <DataCell label={t('admin.section.mailboxes')}>
                      <span className="tabular-nums">{formatCount(item.mailboxes)}</span>
                    </DataCell>
                    <DataCell label={t('admin.domains.catchAll')}>
                      <span className={cn('block truncate', item.catchAll === null && 'text-muted-foreground')} title={item.catchAll ?? undefined}>
                        {item.catchAll ?? t('admin.domains.catchAllNone')}
                      </span>
                    </DataCell>
                    <DataCell kind="actions">
                      <DomainMenu domain={item} onOpen={() => setDomain(item.domain)} onAct={onAct} />
                    </DataCell>
                  </DataRow>
                )
              })}
            </DataTable>
          )}
          <Pager state={pager} />
        </div>
      )}

      <AddDomainDialog
        open={adding}
        onClose={() => setAdding(false)}
        onAdded={(added) => {
          onAdded(added)
          reload()
          setDomain(added.domain)
        }}
      />
    </Page>
  )
}

/** A domain's actions: open it, turn it off or on, delete it (not while it has mailboxes). */
function DomainMenu({ domain, onOpen, onAct }: { domain: AdminDomain; onOpen?: () => void; onAct: (pending: Pending) => void }) {
  const t = useT()
  const notify = useNotify()
  const { reload } = useDomains()

  async function turnOn() {
    const startedAt = Date.now()
    try {
      await setDomainDisabled(domain.domain, false)
      reload()
    } catch (err) {
      notify({ tone: 'danger', text: adminErrorText(err, 'admin.domains.updateFailed'), startedAt })
    }
  }

  return (
    <RowMenu label={t('admin.actionsFor', { name: domain.domain })}>
      {onOpen !== undefined && <DropdownMenuItem onClick={onOpen}>{t('admin.open')}</DropdownMenuItem>}
      {domain.disabled ? (
        <DropdownMenuItem onClick={() => void turnOn()}>{t('admin.turnOn')}</DropdownMenuItem>
      ) : (
        <DropdownMenuItem variant="destructive" onClick={() => onAct({ kind: 'turnOff', domain })}>
          {t('admin.turnOffEllipsis')}
        </DropdownMenuItem>
      )}
      <DropdownMenuSeparator />
      {domain.mailboxes > 0 ? (
        <UnavailableItem reason={t('admin.domains.hasMailboxes', { count: domain.mailboxes })}>{t('admin.deleteEllipsis')}</UnavailableItem>
      ) : (
        <DropdownMenuItem variant="destructive" onClick={() => onAct({ kind: 'delete', domain })}>
          {t('admin.deleteEllipsis')}
        </DropdownMenuItem>
      )}
    </RowMenu>
  )
}

function DomainDialogs({ pending, onClose }: { pending: Pending; onClose: () => void }) {
  const t = useT()
  const { reload } = useDomains()
  const { setDomain } = useScope()
  const name = pending?.domain.domain ?? ''
  return (
    <>
      <TypeToConfirmDialog
        open={pending?.kind === 'turnOff'}
        title={t('admin.domains.turnOffTitle', { domain: name })}
        body={t('admin.domains.turnOffWarning')}
        expected={name}
        typeLabel={t('admin.domains.typeDomain')}
        confirm={t('admin.turnOff')}
        failed="admin.domains.updateFailed"
        onConfirm={async (typed) => {
          await setDomainDisabled(name, true, typed.toLowerCase())
          reload()
        }}
        onClose={onClose}
      />
      <TypeToConfirmDialog
        open={pending?.kind === 'delete'}
        title={t('admin.deleteConfirm', { name })}
        body={t('admin.domains.deleteWarning')}
        expected={name}
        typeLabel={t('admin.domains.typeDomain')}
        confirm={t('admin.domains.delete')}
        failed="admin.domains.removeFailed"
        onConfirm={async () => {
          await removeDomain(name)
          setDomain(null)
          reload()
        }}
        onClose={onClose}
      />
    </>
  )
}

function AddDomainDialog({ open, onClose, onAdded }: { open: boolean; onClose: () => void; onAdded: (added: AddedDomain) => void }) {
  const t = useT()
  const id = useId()
  const [domain, setDomain] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const name = domain.trim().toLowerCase()
    if (!name) return
    setBusy(true)
    setError(null)
    try {
      const added = await addDomain(name)
      setDomain('')
      onClose()
      onAdded(added)
    } catch (err) {
      setError(adminErrorText(err, 'admin.domains.addFailed'))
    } finally {
      setBusy(false)
    }
  }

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
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t('admin.domains.newTitle')}</DialogTitle>
        </DialogHeader>
        <form id={`${id}-form`} className="flex flex-col gap-1.5" onSubmit={(event) => void handleSubmit(event)}>
          <Label htmlFor={`${id}-domain`}>{t('admin.domain')}</Label>
          <Input
            id={`${id}-domain`}
            required
            autoFocus
            autoComplete="off"
            spellCheck={false}
            inputMode="url"
            placeholder="example.org"
            value={domain}
            disabled={busy}
            aria-invalid={error !== null}
            aria-describedby={error !== null ? `${id}-error` : undefined}
            onChange={(event) => setDomain(event.target.value)}
          />
          {error !== null && (
            <p id={`${id}-error`} role="alert" className="text-sm text-destructive">
              {error}
            </p>
          )}
        </form>
        <DialogFooter>
          <CancelButton disabled={busy} />
          <Button type="submit" form={`${id}-form`} disabled={busy}>
            {t('admin.domains.add')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

function DomainPage({
  domain,
  state,
  routedElsewhere,
  onOpen,
  onRecheck,
  onAct,
}: {
  domain: AdminDomain
  state: CheckState | undefined
  routedElsewhere: boolean
  onOpen: (domain: string) => void
  onRecheck: (domain: string) => void
  onAct: (pending: Pending) => void
}) {
  const t = useT()
  const { setDomain } = useScope()
  const name = domain.domain
  useEffect(() => onOpen(name), [name, onOpen])
  const status = domainStatus(domain, state, t)
  const result = lastResult(state)
  const checking = state === undefined || state.status === 'checking'

  return (
    <Page width="wide">
      <div className="flex flex-col gap-2">
        <Button type="button" variant="ghost" size="sm" className="-ms-2 self-start text-muted-foreground" onClick={() => setDomain(null)}>
          <ArrowLeftIcon data-icon="inline-start" className="rtl:-scale-x-100" />
          {t('admin.scope.all')}
        </Button>
        <PageHeader title={name}>
          <StatusBadge tone={status.tone}>{status.text}</StatusBadge>
          {result !== null && (
            <time dateTime={result.checkedAt} title={formatFullDate(result.checkedAt)} className="text-xs text-muted-foreground tabular-nums">
              {t('admin.checkedAt', { time: formatMessageDate(result.checkedAt) })}
            </time>
          )}
          <Button type="button" variant="outline" size="sm" disabled={checking} onClick={() => onRecheck(name)}>
            <RefreshCwIcon data-icon="inline-start" className={cn(checking && 'motion-safe:animate-spin')} />
            {checking ? t('admin.domains.checking') : t('admin.records.checkAgain')}
          </Button>
          <DomainMenu domain={domain} onAct={onAct} />
        </PageHeader>
      </div>

      {routedElsewhere && <RoutedElsewhere domain={name} />}
      <DomainHealth domain={name} state={state} />
      <CatchAll domain={domain} />
      <ClientSettings domain={name} />
    </Page>
  )
}

/** The domain's mail still goes to another server: the operator removes its entry, then restarts. */
function RoutedElsewhere({ domain }: { domain: string }) {
  const t = useT()
  // The webmail runs in the install's container, so the command goes through compose, from the install's folder.
  const command = `docker compose run --rm backend config server-remove ${domain}`
  return (
    <Notice tone="warning">
      <div className="flex flex-col gap-2">
        <p className="font-medium">{t('admin.domains.routedElsewhere')}</p>
        <p>{t('admin.domains.routedElsewhereRun')}</p>
        <div className="flex max-w-xl items-center gap-1 rounded-md border border-current/20 bg-background/60 ps-3">
          <code dir="ltr" className="min-w-0 flex-1 font-mono text-sm break-all text-foreground">
            {command}
          </code>
          <CopyButton text={command} label={t('admin.domains.copyCommand')} />
        </div>
      </div>
    </Notice>
  )
}

// Not an address (no local part), so it can't clash with a mailbox.
const NO_CATCH_ALL = '@'

function CatchAll({ domain }: { domain: AdminDomain }) {
  const t = useT()
  const notify = useNotify()
  const offlineReason = useOfflineReason()
  const { reload: reloadDomains } = useDomains()
  const name = domain.domain
  const load = useCallback(() => listMailboxes(name), [name])
  const { data, error, reload } = useAdminLoad(load)
  const [busy, setBusy] = useState(false)
  const [clearing, setClearing] = useState(false)

  const addresses = (data ?? []).map((mailbox) => mailbox.address)
  // The catch-all can sit on a mailbox in another domain; it still shows as chosen.
  if (domain.catchAll !== null && !addresses.includes(domain.catchAll)) addresses.unshift(domain.catchAll)
  const choices = [{ value: NO_CATCH_ALL, label: t('admin.domains.catchAllNone') }, ...addresses.map((address) => ({ value: address, label: address }))]

  async function apply(mailbox: string | null) {
    const startedAt = Date.now()
    setBusy(true)
    try {
      await setCatchAll(name, mailbox)
      reloadDomains()
    } catch (err) {
      notify({ tone: 'danger', text: adminErrorText(err, 'admin.domains.catchAllFailed'), startedAt })
    } finally {
      setBusy(false)
    }
  }

  return (
    <section className="flex flex-col gap-3" aria-labelledby="domain-catch-all">
      <SectionHeading id="domain-catch-all" title={t('admin.domains.catchAll')} />
      {error !== null ? (
        <Notice
          tone="danger"
          action={
            <Button type="button" variant="outline" size="sm" onClick={reload}>
              {t('admin.retry')}
            </Button>
          }
        >
          {adminErrorText(error, 'admin.mailboxes.loadFailed')}
        </Notice>
      ) : (
        <div className="max-w-md">
          <SearchableSelect
            id="domain-catch-all-select"
            choices={choices}
            value={domain.catchAll ?? NO_CATCH_ALL}
            disabled={data === null || busy || offlineReason !== undefined}
            searchLabel={t('admin.mailboxes.search')}
            noMatch={t('admin.noMatch')}
            onChange={(value) => {
              const mailbox = value === NO_CATCH_ALL ? null : value
              if (mailbox === domain.catchAll) return
              // Clearing it stops mail to unknown addresses arriving anywhere: asked first.
              if (mailbox === null) setClearing(true)
              else void apply(mailbox)
            }}
          />
        </div>
      )}
      <ConfirmDialog
        open={clearing}
        title={t('admin.domains.catchAllClearTitle', { domain: name })}
        body={t('admin.domains.catchAllClearWarning')}
        confirm={t('admin.domains.catchAllClear')}
        failed="admin.domains.catchAllFailed"
        onConfirm={async () => {
          await setCatchAll(name, null)
          reloadDomains()
        }}
        onClose={() => setClearing(false)}
      />
    </section>
  )
}

function ClientSettings({ domain }: { domain: string }) {
  const t = useT()
  const load = useCallback(() => getClientSettings(domain), [domain])
  const { data, error, reload } = useAdminLoad(load)
  return (
    <section className="flex flex-col gap-3" aria-labelledby="domain-client">
      <SectionHeading id="domain-client" title={t('admin.domains.clientSettings')} />
      {error !== null && <AdminLoadError error={error} fallback="admin.domains.clientSettingsFailed" onRetry={reload} />}
      {data === null && error === null && <Skeleton className="h-24 w-full max-w-3xl" />}
      {data !== null && (
        <div className="grid max-w-3xl gap-3 @2xl:grid-cols-2">
          <Endpoint title={t('admin.domains.incoming')} endpoint={data.imap} />
          <Endpoint title={t('admin.domains.outgoing')} endpoint={data.smtp} />
        </div>
      )}
    </section>
  )
}

function Endpoint({ title, endpoint }: { title: string; endpoint: ClientEndpoint }) {
  const t = useT()
  const security = endpoint.security === 'starttls' ? t('admin.domains.starttls') : t('admin.domains.tls')
  const fields = [
    { label: t('admin.domains.host'), value: endpoint.host },
    { label: t('admin.domains.port'), value: String(endpoint.port) },
    { label: t('admin.domains.security'), value: security },
  ]
  return (
    <div className="flex flex-col gap-1 rounded-lg border p-3">
      <h3 className="text-xs font-medium text-muted-foreground">{title}</h3>
      <dl className="flex flex-col">
        {fields.map((field) => (
          <div key={field.label} className="flex items-center gap-2">
            <dt className="w-16 shrink-0 text-xs text-muted-foreground">{field.label}</dt>
            <dd className="flex min-w-0 flex-1 items-center gap-1">
              <code dir="ltr" className="min-w-0 flex-1 font-mono text-sm break-all">
                {field.value}
              </code>
              <CopyButton text={field.value} label={t('admin.domains.copyField', { field: `${title} ${field.label}` })} />
            </dd>
          </div>
        ))}
      </dl>
    </div>
  )
}
