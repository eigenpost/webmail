/**
 * Settings → Domains, administrators only: the bundled mail server's domains, each with whether its
 * records are set and how many mailboxes it has. A domain's records open in place
 * (`?domain=`), split into type, name and value with a copy button each, above the server's
 * check of each area: problems first, what passed folded into one line. Remove stays disabled,
 * the reason written beside it, while the domain has mailboxes.
 */
import { useCallback, useId, useState, type FormEvent, type ReactNode } from 'react'
import { useSearchParams } from 'react-router'
import { CheckIcon, ChevronDownIcon, ChevronRightIcon, CircleAlertIcon, CopyIcon, RefreshCwIcon } from 'lucide-react'
import { AdminHeader, AdminListSkeleton, AdminLoadError } from '@/components/admin/admin-shared'
import { adminErrorText, isNoServer, useAdminDomains, useAdminLoad } from '@/hooks/use-admin'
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
import { Input } from '@imapio/ui/components/input'
import { Label } from '@imapio/ui/components/label'
import { Notice } from '@imapio/ui/components/notice'
import { Skeleton } from '@imapio/ui/components/skeleton'
import { UnavailableIf } from '@/components/unavailable'
import { useOfflineReason } from '@/context/connection-context'
import { useCopyText } from '@/hooks/use-copy-text'
import { addDomain, getDomainRecords, removeDomain } from '@/lib/api'
import type { AdminDomain, DomainCheck } from '@imapio/api/types'
import { parseRecordLine, type RecordLine } from '@/lib/dns-record'
import { cn } from '@imapio/ui/lib/utils'
import { useT, type TranslationKey } from '@/i18n'

export function DomainsSection() {
  const t = useT()
  const { data: domains, error, reload } = useAdminDomains()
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
      <AdminHeader title="settings.section.domains" />

      {!noServer && <AddDomainForm onAdded={reload} />}

      {error !== null && <AdminLoadError error={error} fallback="settings.admin.domains.loadFailed" onRetry={reload} />}

      {domains === null && error === null && <AdminListSkeleton />}

      {domains !== null && domains.length === 0 && <p className="text-sm text-muted-foreground">{t('settings.admin.domains.none')}</p>}

      {domains !== null && domains.length > 0 && (
        <ul className="flex max-w-2xl flex-col gap-1">
          {domains.map((item) => {
            const expanded = open === item.domain
            const recordsId = `domain-records-${item.domain}`
            const reasonId = `domain-remove-reason-${item.domain}`
            return (
              <li key={item.domain} className="flex flex-col rounded-lg border text-sm">
                <div className="flex flex-col gap-2 p-3 sm:flex-row sm:items-center sm:gap-3">
                  <span className="flex min-w-0 flex-1 flex-col gap-1">
                    <span className="break-all font-medium">{item.domain}</span>
                    <span className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
                      <ReadyBadge ready={item.ready} />
                      <span className="tabular-nums">{t('settings.admin.domains.mailboxes', { count: item.mailboxes })}</span>
                    </span>
                  </span>
                  <span className="flex flex-col gap-1 sm:items-end">
                    <span className="flex gap-2">
                      <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        aria-expanded={expanded}
                        aria-controls={expanded ? recordsId : undefined}
                        onClick={() => toggle(item.domain)}
                      >
                        {t('settings.admin.domains.records')}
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
                        {t('settings.admin.domains.remove')}
                      </Button>
                    </span>
                    {/* Said in words, not a tooltip: a finger can't hover. */}
                    {item.mailboxes > 0 && (
                      <span id={reasonId} className="text-xs text-muted-foreground">
                        {t('settings.admin.domains.hasMailboxes')}
                      </span>
                    )}
                  </span>
                </div>
                {expanded && <DomainRecordsPanel id={recordsId} domain={item.domain} />}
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

function ReadyBadge({ ready }: { ready: boolean }) {
  const t = useT()
  return (
    <span
      className={cn(
        'inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 font-medium',
        ready ? 'bg-emerald-500/10 text-emerald-700 dark:text-emerald-400' : 'bg-amber-500/10 text-amber-700 dark:text-amber-400',
      )}
    >
      {ready ? <CheckIcon aria-hidden="true" className="size-3" /> : <CircleAlertIcon aria-hidden="true" className="size-3" />}
      {ready ? t('settings.admin.domains.ready') : t('settings.admin.domains.notReady')}
    </span>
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
      setError(adminErrorText(err, 'settings.admin.domains.addFailed'))
    } finally {
      setBusy(false)
    }
  }

  return (
    <form className="flex max-w-sm flex-col gap-1.5" onSubmit={(event) => void handleSubmit(event)}>
      <Label htmlFor={`${id}-domain`}>{t('settings.admin.domains.new')}</Label>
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
            {t('settings.admin.domains.add')}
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
  dnssec: 'settings.admin.area.dnssec',
  reverse_dns: 'settings.admin.area.ipRev',
  mx: 'settings.admin.area.mx',
  tls: 'settings.admin.area.tls',
  dane: 'settings.admin.area.dane',
  spf: 'settings.admin.area.spf',
  dkim: 'settings.admin.area.dkim',
  dmarc: 'settings.admin.area.dmarc',
  host_tls_rpt: 'settings.admin.area.hostTlsRpt',
  domain_tls_rpt: 'settings.admin.area.domainTlsRpt',
  mta_sts: 'settings.admin.area.mtaSts',
  srv: 'settings.admin.area.srv',
  autoconfig: 'settings.admin.area.autoconfig',
  autodiscover: 'settings.admin.area.autodiscover',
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

function DomainRecordsPanel({ id, domain }: { id: string; domain: string }) {
  const t = useT()
  const load = useCallback(() => getDomainRecords(domain), [domain])
  const { data, error, reload } = useAdminLoad(load)

  // Problems first, then warnings; what passed folds into one line.
  const checks = data?.checks ?? []
  const problems = [
    ...checks.filter(failing),
    ...checks.filter((check) => !failing(check) && check.warnings.length > 0),
  ]
  const passed = checks.filter((check) => !failing(check) && check.warnings.length === 0)
  const lines = (data?.records ?? []).map(parseRecordLine).filter((line) => line !== null)

  return (
    <div id={id} className="flex flex-col gap-5 border-t p-3">
      {error !== null && (
        <Notice
          tone="danger"
          action={
            <Button type="button" variant="outline" size="sm" onClick={reload}>
              {t('settings.shared.retry')}
            </Button>
          }
        >
          {adminErrorText(error, 'settings.admin.records.loadFailed')}
        </Notice>
      )}

      {data === null && error === null && (
        <div className="flex flex-col gap-1.5" role="status">
          <span className="sr-only">{t('settings.admin.loading')}</span>
          {Array.from({ length: 3 }).map((_, i) => (
            <Skeleton key={i} className="h-9 w-full" />
          ))}
        </div>
      )}

      {data !== null && (
        <>
          <section className="flex flex-col gap-2" aria-labelledby={`${id}-records`}>
            <h3 id={`${id}-records`} className="text-sm font-medium">
              {t('settings.admin.records.title')}
            </h3>
            <div
              aria-hidden="true"
              className="hidden gap-3 px-2.5 text-xs font-medium text-muted-foreground sm:grid sm:grid-cols-[3.5rem_minmax(0,2fr)_minmax(0,3fr)]"
            >
              <span>{t('settings.admin.records.type')}</span>
              <span>{t('settings.admin.records.name')}</span>
              <span>{t('settings.admin.records.value')}</span>
            </div>
            <ul className="flex flex-col gap-1">
              {lines.map((line, index) => (
                <RecordRow key={index} line={line} />
              ))}
            </ul>
          </section>

          {checks.length > 0 && (
            <section className="flex flex-col gap-2" aria-labelledby={`${id}-checks`}>
              <div className="flex items-center justify-between gap-2">
                <h3 id={`${id}-checks`} className="text-sm font-medium">
                  {t('settings.admin.records.checks')}
                </h3>
                <Button type="button" variant="ghost" size="sm" onClick={reload}>
                  <RefreshCwIcon data-icon="inline-start" />
                  {t('settings.admin.records.checkAgain')}
                </Button>
              </div>
              <ul className="flex flex-col divide-y rounded-md border">
                {problems.map((check) => (
                  <CheckRow key={check.area} check={check} />
                ))}
                {passed.length > 0 && <PassedRow checks={passed} />}
              </ul>
            </section>
          )}
        </>
      )}
    </div>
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
        <CopyButton text={line.text} label={t('settings.admin.records.copy')} />
      </li>
    )
  }
  return (
    <li className="grid gap-x-3 gap-y-1 rounded-md bg-muted/60 py-1.5 ps-2.5 pe-1 sm:grid-cols-[3.5rem_minmax(0,2fr)_minmax(0,3fr)] sm:items-start">
      <RecordField label={t('settings.admin.records.type')}>
        <code dir="ltr" className="py-1 font-mono text-xs font-medium">
          {line.type}
        </code>
      </RecordField>
      <RecordField label={t('settings.admin.records.name')}>
        <code dir="ltr" className="min-w-0 flex-1 py-1 font-mono text-xs break-all">
          {line.name}
        </code>
        <CopyButton text={line.name} label={t('settings.admin.records.copyName', { type: line.type })} />
      </RecordField>
      <RecordField label={t('settings.admin.records.value')}>
        <code dir="ltr" className="min-w-0 flex-1 py-1 font-mono text-xs break-all">
          {line.value}
        </code>
        <CopyButton text={line.value} label={t('settings.admin.records.copyValue', { type: line.type })} />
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
          {bad ? t('settings.admin.records.failed') : t('settings.admin.records.warning')}
        </span>
      </div>
      <div className="flex flex-col gap-1.5 ps-6">
        <CheckLines lines={check.errors} label={t('settings.admin.records.errors')} className="text-destructive" />
        <CheckLines lines={check.warnings} label={t('settings.admin.records.warnings')} className="text-amber-700 dark:text-amber-400" />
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
              {t('settings.admin.records.howToFix')}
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
          {t('settings.admin.records.passed', { count: checks.length })}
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
      setError(adminErrorText(err, 'settings.admin.domains.removeFailed'))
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
          <AlertDialogTitle>{t('settings.admin.domains.removeTitle', { domain: kept?.domain ?? '' })}</AlertDialogTitle>
        </AlertDialogHeader>
        {error && <Notice tone="danger">{error}</Notice>}
        <AlertDialogFooter>
          <AlertDialogCancel disabled={pending}>{t('common.cancel')}</AlertDialogCancel>
          <AlertDialogAction variant="destructive" disabled={pending} focusableWhenDisabled onClick={() => void handleConfirm()}>
            {t('settings.admin.domains.removeConfirm')}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}
