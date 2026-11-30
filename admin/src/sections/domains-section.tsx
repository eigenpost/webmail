/**
 * The admin app's Domains page: the bundled mail server's domains, shown at once from the last known
 * DNS check, each row's readiness filling in when it was never checked or is out of date. A domain's
 * details open in place (`?domain=`): its records at once, split into type, name and value with a copy
 * button each, the checks filling in under them (problems first, what passed folded into one line),
 * then its catch-all, the settings a mail app needs, and turning it off. Remove stays disabled, the
 * reason written beside it, while the domain has mailboxes.
 */
import { useCallback, useEffect, useId, useRef, useState, type FormEvent, type ReactNode } from 'react'
import { useSearchParams } from 'react-router'
import { CheckIcon, ChevronDownIcon, ChevronRightIcon, CircleAlertIcon, CopyIcon, RefreshCwIcon } from 'lucide-react'
import { AdminHeader, AdminListSkeleton, AdminLoadError, StatusBadge } from '@/sections/admin-shared'
import { adminErrorText, isNoServer, useAdminDomains, useAdminLoad } from '@/use-admin'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@imapio/ui/components/alert-dialog'
import { Button } from '@imapio/ui/components/button'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@imapio/ui/components/collapsible'
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@imapio/ui/components/dialog'
import { Input } from '@imapio/ui/components/input'
import { Label } from '@imapio/ui/components/label'
import { Notice } from '@imapio/ui/components/notice'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@imapio/ui/components/select'
import { Skeleton } from '@imapio/ui/components/skeleton'
import { UnavailableIf } from '@imapio/ui/components/unavailable'
import { useNotify } from '@imapio/ui/lib/notify'
import { useOfflineReason } from '@/offline'
import { useCopyText } from '@imapio/ui/hooks/use-copy-text'
import {
  addDomain,
  getClientSettings,
  getDomainChecks,
  getDomainRecords,
  listMailboxes,
  recheckDomain,
  removeDomain,
  setCatchAll,
  setDomainDisabled,
} from '@imapio/api'
import type { AdminDomain, ClientEndpoint, DomainCheck, DomainChecks } from '@imapio/api/types'
import { formatMessageDate } from '@imapio/i18n/format-date'
import { parseRecordLine, type RecordLine } from '@/dns-record'
import { cn } from '@imapio/ui/lib/utils'
import { useT, type TranslationKey } from '@/i18n'

/** A result older than this is checked again, as the server itself does. */
const STALE_MS = 5 * 60 * 1000

type CheckState =
  | { status: 'checking'; last: DomainChecks | null }
  | { status: 'done'; data: DomainChecks }
  | { status: 'failed'; error: unknown; last: DomainChecks | null }

function lastResult(state: CheckState | undefined): DomainChecks | null {
  if (state === undefined) return null
  return state.status === 'done' ? state.data : state.last
}

function isStale(checkedAt: string | null): boolean {
  if (checkedAt === null) return true
  const at = Date.parse(checkedAt)
  return Number.isNaN(at) || Date.now() - at > STALE_MS
}

/**
 * Each domain's checks, fetched one request per domain after the list has shown, and only for a
 * domain never checked or out of date. Check again asks the server to check afresh.
 */
function useDomainChecks(domains: AdminDomain[] | null) {
  const [states, setStates] = useState<Record<string, CheckState>>({})
  const asked = useRef(new Set<string>())

  const run = useCallback((domain: string, fresh: boolean) => {
    asked.current.add(domain)
    setStates((previous) => ({ ...previous, [domain]: { status: 'checking', last: lastResult(previous[domain]) } }))
    ;(fresh ? recheckDomain(domain) : getDomainChecks(domain))
      .then((data) => setStates((previous) => ({ ...previous, [domain]: { status: 'done', data } })))
      .catch((error: unknown) => {
        console.warn(`Checking ${domain} failed`, error)
        setStates((previous) => ({ ...previous, [domain]: { status: 'failed', error, last: lastResult(previous[domain]) } }))
      })
  }, [])

  useEffect(() => {
    if (domains === null) return
    for (const item of domains) {
      if (asked.current.has(item.domain)) continue
      if (item.ready !== null && !isStale(item.checkedAt)) continue
      run(item.domain, false)
    }
  }, [domains, run])

  /** The details need the full checks, which the list doesn't carry: fetched once when opened. */
  const ensure = useCallback(
    (domain: string) => {
      if (!asked.current.has(domain)) run(domain, false)
    },
    [run],
  )
  const recheck = useCallback((domain: string) => run(domain, true), [run])
  return { states, ensure, recheck }
}

export function DomainsSection() {
  const t = useT()
  const { data: domains, error, reload } = useAdminDomains()
  const checks = useDomainChecks(domains)
  const [params, setParams] = useSearchParams()
  const open = params.get('domain')
  const [removing, setRemoving] = useState<AdminDomain | null>(null)

  function toggle(domain: string) {
    setParams(
      (previous) => {
        const next = new URLSearchParams(previous)
        if (next.get('domain') === domain) next.delete('domain')
        else next.set('domain', domain)
        return next
      },
      { replace: true },
    )
  }

  const noServer = isNoServer(error)

  return (
    <div className="flex flex-col gap-6">
      <AdminHeader title="admin.section.domains" />

      {!noServer && <AddDomainForm onAdded={reload} />}

      {error !== null && <AdminLoadError error={error} fallback="admin.domains.loadFailed" onRetry={reload} />}

      {domains === null && error === null && <AdminListSkeleton />}

      {domains !== null && domains.length === 0 && <p className="text-sm text-muted-foreground">{t('admin.domains.none')}</p>}

      {domains !== null && domains.length > 0 && (
        <ul className="flex max-w-3xl flex-col gap-1">
          {domains.map((item) => {
            const expanded = open === item.domain
            const detailsId = `domain-details-${item.domain}`
            const reasonId = `domain-remove-reason-${item.domain}`
            return (
              <li key={item.domain} className="flex flex-col rounded-lg border text-sm">
                <div className="flex flex-col gap-2 p-3 sm:flex-row sm:items-center sm:gap-3">
                  <span className="flex min-w-0 flex-1 flex-col gap-1">
                    <span className={cn('font-medium break-all', item.disabled && 'text-muted-foreground')}>{item.domain}</span>
                    <span className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
                      {item.disabled && <StatusBadge tone="neutral">{t('admin.domains.off')}</StatusBadge>}
                      <Readiness domain={item} state={checks.states[item.domain]} />
                      <span className="tabular-nums">{t('admin.domains.mailboxes', { count: item.mailboxes })}</span>
                    </span>
                  </span>
                  <span className="flex flex-col gap-1 sm:items-end">
                    <span className="flex gap-2">
                      <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        aria-expanded={expanded}
                        aria-controls={expanded ? detailsId : undefined}
                        onClick={() => toggle(item.domain)}
                      >
                        {t('admin.domains.details')}
                        <ChevronDownIcon data-icon="inline-end" className={cn('transition-transform', expanded && 'rotate-180')} />
                      </Button>
                      <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        disabled={item.mailboxes > 0}
                        aria-describedby={item.mailboxes > 0 ? reasonId : undefined}
                        onClick={() => setRemoving(item)}
                      >
                        {t('admin.domains.remove')}
                      </Button>
                    </span>
                    {/* Said in words, not a tooltip: a finger can't hover. */}
                    {item.mailboxes > 0 && (
                      <span id={reasonId} className="text-xs text-muted-foreground">
                        {t('admin.domains.hasMailboxes')}
                      </span>
                    )}
                  </span>
                </div>
                {expanded && (
                  <DomainPanel
                    id={detailsId}
                    domain={item}
                    checks={checks.states[item.domain]}
                    onOpen={checks.ensure}
                    onRecheck={checks.recheck}
                    onChanged={reload}
                  />
                )}
              </li>
            )
          })}
        </ul>
      )}

      <RemoveDomainDialog
        domain={removing}
        onOpenChange={(next) => {
          if (!next) setRemoving(null)
        }}
        onRemoved={reload}
      />
    </div>
  )
}

/** The row's readiness: the freshest result known, "Checking…" while the first is on its way. */
function Readiness({ domain, state }: { domain: AdminDomain; state: CheckState | undefined }) {
  const t = useT()
  const ready = lastResult(state)?.ready ?? domain.ready
  if (ready === null) {
    if (state?.status === 'failed') return <StatusBadge tone="neutral">{t('admin.domains.notChecked')}</StatusBadge>
    return (
      <span role="status">
        <StatusBadge tone="neutral">{t('admin.domains.checking')}</StatusBadge>
      </span>
    )
  }
  return ready ? (
    <StatusBadge tone="good" icon={<CheckIcon aria-hidden="true" />}>
      {t('admin.domains.ready')}
    </StatusBadge>
  ) : (
    <StatusBadge tone="warning" icon={<CircleAlertIcon aria-hidden="true" />}>
      {t('admin.domains.notReady')}
    </StatusBadge>
  )
}

function AddDomainForm({ onAdded }: { onAdded: () => void }) {
  const t = useT()
  const id = useId()
  const offlineReason = useOfflineReason()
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
      await addDomain(name)
      setDomain('')
      onAdded()
    } catch (err) {
      setError(adminErrorText(err, 'admin.domains.addFailed'))
    } finally {
      setBusy(false)
    }
  }

  return (
    <form className="flex max-w-sm flex-col gap-1.5" onSubmit={(event) => void handleSubmit(event)}>
      <Label htmlFor={`${id}-domain`}>{t('admin.domains.new')}</Label>
      <div className="flex gap-2">
        <Input
          id={`${id}-domain`}
          required
          autoComplete="off"
          spellCheck={false}
          inputMode="url"
          placeholder="example.org"
          className="min-w-0 flex-1"
          value={domain}
          aria-invalid={error !== null}
          aria-describedby={error !== null ? `${id}-error` : undefined}
          onChange={(event) => setDomain(event.target.value)}
        />
        <UnavailableIf reason={offlineReason}>
          <Button type="submit" disabled={busy}>
            {t('admin.domains.add')}
          </Button>
        </UnavailableIf>
      </div>
      {error !== null && (
        <p id={`${id}-error`} role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}
    </form>
  )
}

/** The check areas by their key in the answer, in people's words; an unknown key shows as sent. */
const AREA_NAMES: Record<string, TranslationKey> = {
  dnssec: 'admin.area.dnssec',
  reverse_dns: 'admin.area.ipRev',
  mx: 'admin.area.mx',
  tls: 'admin.area.tls',
  dane: 'admin.area.dane',
  spf: 'admin.area.spf',
  dkim: 'admin.area.dkim',
  dmarc: 'admin.area.dmarc',
  host_tls_rpt: 'admin.area.hostTlsRpt',
  domain_tls_rpt: 'admin.area.domainTlsRpt',
  mta_sts: 'admin.area.mtaSts',
  srv: 'admin.area.srv',
  autoconfig: 'admin.area.autoconfig',
  autodiscover: 'admin.area.autodiscover',
}

function useAreaName(): (area: string) => string {
  const t = useT()
  return (area) => {
    const key = AREA_NAMES[area]
    return key === undefined ? area : t(key)
  }
}

function failing(check: DomainCheck): boolean {
  return !check.ok || check.errors.length > 0
}

function DomainPanel({
  id,
  domain,
  checks,
  onOpen,
  onRecheck,
  onChanged,
}: {
  id: string
  domain: AdminDomain
  checks: CheckState | undefined
  onOpen: (domain: string) => void
  onRecheck: (domain: string) => void
  onChanged: () => void
}) {
  const t = useT()
  const name = domain.domain
  useEffect(() => onOpen(name), [name, onOpen])
  const load = useCallback(() => getDomainRecords(name), [name])
  const { data, error, reload } = useAdminLoad(load)
  const lines = (data?.records ?? []).map(parseRecordLine).filter((line) => line !== null)

  return (
    <div id={id} className="flex flex-col gap-6 border-t p-3">
      <section className="flex flex-col gap-2" aria-labelledby={`${id}-records`}>
        <h3 id={`${id}-records`} className="text-sm font-medium">
          {t('admin.records.title')}
        </h3>
        {error !== null && (
          <Notice
            tone="danger"
            action={
              <Button type="button" variant="outline" size="sm" onClick={reload}>
                {t('admin.retry')}
              </Button>
            }
          >
            {adminErrorText(error, 'admin.records.loadFailed')}
          </Notice>
        )}
        {data === null && error === null && <PanelSkeleton rows={3} />}
        {data !== null && (
          <>
            <div
              aria-hidden="true"
              className="hidden gap-3 px-2.5 text-xs font-medium text-muted-foreground sm:grid sm:grid-cols-[3.5rem_minmax(0,2fr)_minmax(0,3fr)]"
            >
              <span>{t('admin.records.type')}</span>
              <span>{t('admin.records.name')}</span>
              <span>{t('admin.records.value')}</span>
            </div>
            <ul className="flex flex-col gap-1">
              {lines.map((line, index) => (
                <RecordRow key={index} line={line} />
              ))}
            </ul>
          </>
        )}
      </section>

      <ChecksBlock id={id} state={checks} onRecheck={() => onRecheck(name)} />
      <CatchAllBlock id={id} domain={domain} onChanged={onChanged} />
      <ClientSettingsBlock id={id} domain={name} />
      <DisableBlock id={id} domain={domain} onChanged={onChanged} />
    </div>
  )
}

function PanelSkeleton({ rows }: { rows: number }) {
  const t = useT()
  return (
    <div className="flex flex-col gap-1.5" role="status">
      <span className="sr-only">{t('admin.loading')}</span>
      {Array.from({ length: rows }).map((_, i) => (
        <Skeleton key={i} className="h-9 w-full" />
      ))}
    </div>
  )
}

function ChecksBlock({ id, state, onRecheck }: { id: string; state: CheckState | undefined; onRecheck: () => void }) {
  const t = useT()
  const shown = lastResult(state)
  const checking = state === undefined || state.status === 'checking'
  // Problems first, then warnings; what passed folds into one line.
  const checks = shown?.checks ?? []
  const problems = [...checks.filter(failing), ...checks.filter((check) => !failing(check) && check.warnings.length > 0)]
  const passed = checks.filter((check) => !failing(check) && check.warnings.length === 0)

  return (
    <section className="flex flex-col gap-2" aria-labelledby={`${id}-checks`} aria-busy={checking}>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 id={`${id}-checks`} className="flex items-baseline gap-2 text-sm font-medium">
          {t('admin.records.checks')}
          {shown !== null && (
            <span className="text-xs font-normal text-muted-foreground">
              {t('admin.records.checkedAt', { time: formatMessageDate(shown.checkedAt) })}
            </span>
          )}
        </h3>
        <Button type="button" variant="ghost" size="sm" disabled={checking} onClick={onRecheck}>
          <RefreshCwIcon data-icon="inline-start" className={cn(checking && 'motion-safe:animate-spin')} />
          {checking ? t('admin.domains.checking') : t('admin.records.checkAgain')}
        </Button>
      </div>
      {state?.status === 'failed' && <Notice tone="danger">{adminErrorText(state.error, 'admin.records.checkFailed')}</Notice>}
      {shown === null && checking && <PanelSkeleton rows={2} />}
      {checks.length > 0 && (
        <ul className="flex flex-col divide-y rounded-md border">
          {problems.map((check) => (
            <CheckRow key={check.area} check={check} />
          ))}
          {passed.length > 0 && <PassedRow checks={passed} />}
        </ul>
      )}
    </section>
  )
}

// Not an address (no local part), so it can't clash with a mailbox.
const NO_CATCH_ALL = '@'

function CatchAllBlock({ id, domain, onChanged }: { id: string; domain: AdminDomain; onChanged: () => void }) {
  const t = useT()
  const notify = useNotify()
  const offlineReason = useOfflineReason()
  const name = domain.domain
  const load = useCallback(() => listMailboxes(name), [name])
  const { data, error, reload } = useAdminLoad(load)
  const [busy, setBusy] = useState(false)

  const addresses = (data ?? []).map((mailbox) => mailbox.address)
  // The catch-all can sit on a mailbox in another domain; it still shows as chosen.
  if (domain.catchAll !== null && !addresses.includes(domain.catchAll)) addresses.unshift(domain.catchAll)
  const items = [{ value: NO_CATCH_ALL, label: t('admin.domains.catchAllNone') }, ...addresses.map((address) => ({ value: address, label: address }))]

  async function choose(value: string) {
    const mailbox = value === NO_CATCH_ALL ? null : value
    if (mailbox === domain.catchAll) return
    const startedAt = Date.now()
    setBusy(true)
    try {
      await setCatchAll(name, mailbox)
      onChanged()
    } catch (err) {
      notify({ tone: 'danger', text: adminErrorText(err, 'admin.domains.catchAllFailed'), startedAt })
    } finally {
      setBusy(false)
    }
  }

  return (
    <section className="flex max-w-md flex-col gap-1.5">
      <Label htmlFor={`${id}-catch-all`} className="text-sm font-medium">
        {t('admin.domains.catchAll')}
      </Label>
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
        <Select
          value={domain.catchAll ?? NO_CATCH_ALL}
          disabled={data === null || busy || offlineReason !== undefined}
          onValueChange={(value) => {
            if (typeof value === 'string') void choose(value)
          }}
          items={items}
        >
          <SelectTrigger id={`${id}-catch-all`} className="w-full">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {items.map((item) => (
              <SelectItem key={item.value} value={item.value}>
                <span className="truncate">{item.label}</span>
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      )}
    </section>
  )
}

function ClientSettingsBlock({ id, domain }: { id: string; domain: string }) {
  const t = useT()
  const load = useCallback(() => getClientSettings(domain), [domain])
  const { data, error, reload } = useAdminLoad(load)
  return (
    <section className="flex flex-col gap-2" aria-labelledby={`${id}-client`}>
      <h3 id={`${id}-client`} className="text-sm font-medium">
        {t('admin.domains.clientSettings')}
      </h3>
      {error !== null && (
        <Notice
          tone="danger"
          action={
            <Button type="button" variant="outline" size="sm" onClick={reload}>
              {t('admin.retry')}
            </Button>
          }
        >
          {adminErrorText(error, 'admin.domains.clientSettingsFailed')}
        </Notice>
      )}
      {data === null && error === null && <PanelSkeleton rows={2} />}
      {data !== null && (
        <div className="grid gap-2 sm:grid-cols-2">
          <EndpointCard title={t('admin.domains.incoming')} endpoint={data.imap} />
          <EndpointCard title={t('admin.domains.outgoing')} endpoint={data.smtp} />
        </div>
      )}
    </section>
  )
}

function EndpointCard({ title, endpoint }: { title: string; endpoint: ClientEndpoint }) {
  const t = useT()
  const security = endpoint.security === 'starttls' ? t('admin.domains.starttls') : t('admin.domains.tls')
  const fields = [
    { label: t('admin.domains.host'), value: endpoint.host },
    { label: t('admin.domains.port'), value: String(endpoint.port) },
    { label: t('admin.domains.security'), value: security },
  ]
  return (
    <div className="flex flex-col gap-1 rounded-md bg-muted/60 p-2.5">
      <h4 className="text-xs font-medium">{title}</h4>
      <dl className="flex flex-col">
        {fields.map((field) => (
          <div key={field.label} className="flex items-center gap-2">
            <dt className="w-16 shrink-0 text-xs text-muted-foreground">{field.label}</dt>
            <dd className="flex min-w-0 flex-1 items-center gap-1">
              <code dir="ltr" className="min-w-0 flex-1 font-mono text-xs break-all">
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

function DisableBlock({ id, domain, onChanged }: { id: string; domain: AdminDomain; onChanged: () => void }) {
  const t = useT()
  const notify = useNotify()
  const offlineReason = useOfflineReason()
  const [confirming, setConfirming] = useState(false)
  const [busy, setBusy] = useState(false)

  async function turnOn() {
    const startedAt = Date.now()
    setBusy(true)
    try {
      await setDomainDisabled(domain.domain, false)
      onChanged()
    } catch (err) {
      notify({ tone: 'danger', text: adminErrorText(err, 'admin.domains.updateFailed'), startedAt })
    } finally {
      setBusy(false)
    }
  }

  return (
    <section className="flex flex-col items-start gap-1.5" aria-labelledby={`${id}-state`}>
      <h3 id={`${id}-state`} className="sr-only">
        {t('admin.domains.state')}
      </h3>
      <UnavailableIf reason={offlineReason}>
        {domain.disabled ? (
          <Button type="button" variant="outline" size="sm" disabled={busy} onClick={() => void turnOn()}>
            {t('admin.domains.turnOn')}
          </Button>
        ) : (
          <Button type="button" variant="outline" size="sm" className="hover:text-destructive" onClick={() => setConfirming(true)}>
            {t('admin.domains.turnOff')}
          </Button>
        )}
      </UnavailableIf>
      <TurnOffDialog
        domain={confirming ? domain.domain : null}
        onClose={() => setConfirming(false)}
        onDone={onChanged}
      />
    </section>
  )
}

function TurnOffDialog({ domain, onClose, onDone }: { domain: string | null; onClose: () => void; onDone: () => void }) {
  const t = useT()
  const id = useId()
  const [typed, setTyped] = useState('')
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [kept, setKept] = useState(domain)
  if (domain !== null && domain !== kept) {
    setKept(domain)
    setTyped('')
    setError(null)
  }
  const matches = kept !== null && typed.trim().toLowerCase() === kept.toLowerCase()

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (domain === null || !matches) return
    setPending(true)
    setError(null)
    try {
      await setDomainDisabled(domain, true, typed.trim().toLowerCase())
      onClose()
      onDone()
    } catch (err) {
      setError(adminErrorText(err, 'admin.domains.updateFailed'))
    } finally {
      setPending(false)
    }
  }

  return (
    <Dialog
      open={domain !== null}
      onOpenChange={(open) => {
        if (!open && !pending) onClose()
      }}
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle className="break-all">{t('admin.domains.turnOffTitle', { domain: kept ?? '' })}</DialogTitle>
        </DialogHeader>
        <p className="text-sm text-muted-foreground">{t('admin.domains.turnOffWarning')}</p>
        {error && <Notice tone="danger">{error}</Notice>}
        <form id={`${id}-form`} className="flex flex-col gap-4" onSubmit={(event) => void handleSubmit(event)}>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${id}-confirm`}>{t('admin.domains.typeDomain')}</Label>
            <Input
              id={`${id}-confirm`}
              required
              autoFocus
              autoComplete="off"
              spellCheck={false}
              value={typed}
              disabled={pending}
              onChange={(event) => setTyped(event.target.value)}
            />
          </div>
        </form>
        <DialogFooter>
          <Button type="submit" form={`${id}-form`} variant="destructive" disabled={pending || !matches}>
            {t('admin.domains.turnOffConfirm')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

function CopyButton({ text, label }: { text: string; label: string }) {
  const copy = useCopyText()
  return (
    <Button type="button" variant="ghost" size="icon-sm" className="shrink-0" aria-label={label} onClick={() => void copy(text)}>
      <CopyIcon />
    </Button>
  )
}

function RecordRow({ line }: { line: RecordLine }) {
  const t = useT()
  if (line.kind === 'comment') {
    return <li className="px-2.5 py-1 text-xs break-words text-muted-foreground">{line.text}</li>
  }
  if (line.kind === 'raw') {
    return (
      <li className="flex items-start gap-1 rounded-md bg-muted/60 py-1 ps-2.5 pe-1">
        <code dir="ltr" className="min-w-0 flex-1 py-1 font-mono text-xs break-all whitespace-pre-wrap">
          {line.text}
        </code>
        <CopyButton text={line.text} label={t('admin.records.copy')} />
      </li>
    )
  }
  return (
    <li className="grid gap-x-3 gap-y-1 rounded-md bg-muted/60 py-1.5 ps-2.5 pe-1 sm:grid-cols-[3.5rem_minmax(0,2fr)_minmax(0,3fr)] sm:items-start">
      <RecordField label={t('admin.records.type')}>
        <code dir="ltr" className="py-1 font-mono text-xs font-medium">
          {line.type}
        </code>
      </RecordField>
      <RecordField label={t('admin.records.name')}>
        <code dir="ltr" className="min-w-0 flex-1 py-1 font-mono text-xs break-all">
          {line.name}
        </code>
        <CopyButton text={line.name} label={t('admin.records.copyName', { type: line.type })} />
      </RecordField>
      <RecordField label={t('admin.records.value')}>
        <code dir="ltr" className="min-w-0 flex-1 py-1 font-mono text-xs break-all">
          {line.value}
        </code>
        <CopyButton text={line.value} label={t('admin.records.copyValue', { type: line.type })} />
      </RecordField>
    </li>
  )
}

/** One field of a record; on a phone the fields stack, each with its label. */
function RecordField({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex min-w-0 flex-col sm:flex-row sm:items-start sm:gap-1">
      <span className="text-xs text-muted-foreground sm:sr-only">{label}</span>
      <div className="flex min-w-0 items-start gap-1">{children}</div>
    </div>
  )
}

function CheckRow({ check }: { check: DomainCheck }) {
  const t = useT()
  const areaName = useAreaName()
  const bad = failing(check)
  return (
    <li className="flex flex-col gap-1.5 px-2.5 py-2">
      <div className="flex items-center gap-2">
        <CircleAlertIcon
          aria-hidden="true"
          className={cn('size-4 shrink-0', bad ? 'text-destructive' : 'text-amber-700 dark:text-amber-400')}
        />
        <span className="min-w-0 flex-1 font-medium break-words">{areaName(check.area)}</span>
        <span className={cn('text-xs', bad ? 'text-destructive' : 'text-amber-700 dark:text-amber-400')}>
          {bad ? t('admin.records.failed') : t('admin.records.warning')}
        </span>
      </div>
      <div className="flex flex-col gap-1.5 ps-6">
        <CheckLines lines={check.errors} label={t('admin.records.errors')} className="text-destructive" />
        <CheckLines lines={check.warnings} label={t('admin.records.warnings')} className="text-amber-700 dark:text-amber-400" />
        {check.instructions.length > 0 && (
          <Collapsible>
            <CollapsibleTrigger
              render={
                <Button
                  type="button"
                  variant="ghost"
                  size="xs"
                  className="-ms-2 text-muted-foreground [&[data-panel-open]>svg]:rotate-90 rtl:[&[data-panel-open]>svg]:-rotate-90"
                />
              }
            >
              <ChevronRightIcon className="transition-transform duration-(--motion-fast) ease-motion rtl:-scale-x-100" />
              {t('admin.records.howToFix')}
            </CollapsibleTrigger>
            <CollapsibleContent className="pt-1">
              <ul className="flex flex-col gap-1 text-xs text-muted-foreground">
                {check.instructions.map((line, index) => (
                  <li key={index} className="break-words whitespace-pre-wrap">
                    {line}
                  </li>
                ))}
              </ul>
            </CollapsibleContent>
          </Collapsible>
        )}
      </div>
    </li>
  )
}

function PassedRow({ checks }: { checks: DomainCheck[] }) {
  const t = useT()
  const areaName = useAreaName()
  return (
    <li className="px-2.5 py-1.5">
      <Collapsible>
        <CollapsibleTrigger
          render={
            <Button
              type="button"
              variant="ghost"
              size="sm"
              className="-ms-2 text-muted-foreground [&[data-panel-open]>svg:last-child]:rotate-90 rtl:[&[data-panel-open]>svg:last-child]:-rotate-90"
            />
          }
        >
          <CheckIcon aria-hidden="true" className="text-emerald-700 dark:text-emerald-400" />
          {t('admin.records.passed', { count: checks.length })}
          <ChevronRightIcon className="transition-transform duration-(--motion-fast) ease-motion rtl:-scale-x-100" />
        </CollapsibleTrigger>
        <CollapsibleContent>
          <ul className="flex flex-wrap gap-x-3 gap-y-1 pt-1 pb-1 ps-6 text-xs text-muted-foreground">
            {checks.map((check) => (
              <li key={check.area}>{areaName(check.area)}</li>
            ))}
          </ul>
        </CollapsibleContent>
      </Collapsible>
    </li>
  )
}

function CheckLines({ lines, label, className }: { lines: string[]; label: string; className: string }) {
  if (lines.length === 0) return null
  return (
    <div className="flex flex-col gap-0.5">
      <span className="sr-only">{label}</span>
      <ul className={cn('flex flex-col gap-0.5 text-xs', className)}>
        {lines.map((line, index) => (
          <li key={index} className="break-words whitespace-pre-wrap">
            {line}
          </li>
        ))}
      </ul>
    </div>
  )
}

function RemoveDomainDialog({
  domain,
  onOpenChange,
  onRemoved,
}: {
  domain: AdminDomain | null
  onOpenChange: (open: boolean) => void
  onRemoved: () => void
}) {
  const t = useT()
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<string | null>(null)
  // The name stays while the dialog animates closed.
  const [kept, setKept] = useState(domain)
  if (domain !== null && domain !== kept) {
    setKept(domain)
    setError(null)
  }

  async function handleConfirm() {
    if (domain === null) return
    setPending(true)
    setError(null)
    try {
      await removeDomain(domain.domain)
      onOpenChange(false)
      onRemoved()
    } catch (err) {
      setError(adminErrorText(err, 'admin.domains.removeFailed'))
    } finally {
      setPending(false)
    }
  }

  return (
    <AlertDialog
      open={domain !== null}
      onOpenChange={(next) => {
        if (!pending) onOpenChange(next)
      }}
    >
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{t('admin.domains.removeTitle', { domain: kept?.domain ?? '' })}</AlertDialogTitle>
        </AlertDialogHeader>
        {error && <Notice tone="danger">{error}</Notice>}
        <AlertDialogFooter>
          <AlertDialogCancel disabled={pending}>{t('common.cancel')}</AlertDialogCancel>
          <AlertDialogAction variant="destructive" disabled={pending} focusableWhenDisabled onClick={() => void handleConfirm()}>
            {t('admin.domains.removeConfirm')}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}
