/**
 * A domain's Import mail page: copies the domain's mailboxes from another IMAP server into the one
 * Imapio runs. An import starts from a dialog; once the source server is entered it is asked what it
 * is (Stalwart, Dovecot), whether it has filters and where its contacts are, so the form fills in and
 * asks how to sign in as each mailbox only when the server can't be told. The import signs in signing in at the other server as its administrator or
 * with each mailbox's own password; the page then shows the latest job, one row per mailbox. The server
 * sends no progress of its own, so while a job runs the page asks again every few seconds and stops once
 * it has ended. Mailboxes given a new password are listed at the end, each linked to its panel, where
 * the password is set. Passwords typed here go in the request and nowhere else. The source's ManageSieve
 * server is optional: left closed, the server looks for it on the IMAP host.
 */
import { useEffect, useId, useState, type FormEvent } from 'react'
import { Link } from 'react-router'
import { ChevronRightIcon, ImportIcon, LoaderCircleIcon, PlusIcon, XIcon } from 'lucide-react'
import { ApiError, listImports, probeImport, startImport, stopImport } from '@imapio/api'
import type { ImportForm, ImportJob, ImportJobState, ImportMailbox, ImportMailboxState, ImportProbe, ServerEndpoint } from '@imapio/api/types'
import { Button } from '@imapio/ui/components/button'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@imapio/ui/components/collapsible'
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@imapio/ui/components/dialog'
import { Input } from '@imapio/ui/components/input'
import { Label } from '@imapio/ui/components/label'
import { Notice } from '@imapio/ui/components/notice'
import { Textarea } from '@imapio/ui/components/textarea'
import { Unavailable, UnavailableIf } from '@imapio/ui/components/unavailable'
import { useNotify } from '@imapio/ui/lib/notify'
import { cn } from '@imapio/ui/lib/utils'
import {
  AdminListSkeleton,
  AdminLoadError,
  CancelButton,
  ConfirmDialog,
  EmptyLine,
  Facts,
  Page,
  PageHeader,
  SectionHeading,
  StatusBadge,
  Time,
  type StatusTone,
} from '@/sections/admin-shared'
import { DataCell, DataRow, DataTable, RefreshButton } from '@/data-table'
import { EndpointFields } from '@/server-fields'
import { emptyEndpoint, endpointComplete } from '@/server-endpoint'
import { adminErrorText, isNoServer, useAdminLoad } from '@/use-admin'
import { domainPath, useRouteDomain } from '@/domains-state'
import { useOfflineReason } from '@/offline'
import { formatCount } from '@/format'
import { useT, type TranslationKey } from '@/i18n'

/** How often a running job is asked for again. */
const RUNNING_REFRESH_MS = 5000

/** The most addresses one import takes. */
const MAX_MAILBOXES = 1000

// A dot-atom local part, as the Mailboxes page takes one.
const LOCAL_PART = /^[A-Za-z0-9!#$%&'*+/=?^_`{|}~-]+(\.[A-Za-z0-9!#$%&'*+/=?^_`{|}~-]+)*$/

const JOB_STATES: Record<ImportJobState, { key: TranslationKey; tone: StatusTone }> = {
  running: { key: 'admin.import.state.running', tone: 'neutral' },
  stopped: { key: 'admin.import.state.stopped', tone: 'warning' },
  finished: { key: 'admin.import.state.finished', tone: 'good' },
}

const MAILBOX_STATES: Record<ImportMailboxState, { key: TranslationKey; tone: StatusTone }> = {
  waiting: { key: 'admin.import.mailbox.waiting', tone: 'neutral' },
  copying: { key: 'admin.import.mailbox.copying', tone: 'neutral' },
  done: { key: 'admin.import.mailbox.done', tone: 'good' },
  failed: { key: 'admin.import.mailbox.failed', tone: 'bad' },
  stopped: { key: 'admin.import.mailbox.stopped', tone: 'warning' },
}

const ERRORS: Record<string, TranslationKey> = {
  source_sign_in_failed: 'admin.import.error.sourceSignIn',
  source_unavailable: 'admin.import.error.sourceUnavailable',
  bundled_unavailable: 'admin.import.error.bundledUnavailable',
  password_changed: 'admin.import.error.passwordChanged',
  no_password: 'admin.import.error.noPassword',
  rejected: 'admin.import.error.rejected',
  internal_error: 'admin.import.error.internal',
  form_unknown: 'admin.import.error.formUnknown',
}

// Not a failure of the mailbox: it is done, and the Filters column says what went wrong.
const FILTERS_FAILED = 'filters_failed'

/** The ManageSieve server where the server would look for it: the usual port, STARTTLS. */
function emptySieve(): ServerEndpoint {
  return { host: '', port: 4190, tls: 'starttls' }
}

/** The server kinds asked for when the source can't be told, in words, and the sign-in form each uses. */
const KINDS: ReadonlyArray<{ value: ImportForm; label: TranslationKey }> = [
  { value: 'target%master', label: 'admin.import.form.stalwart' },
  { value: 'target*master', label: 'admin.import.form.dovecot' },
  { value: 'authzid', label: 'admin.import.form.other' },
]

const SERVER_NAMES: Record<ImportProbe['server'], TranslationKey> = {
  stalwart: 'admin.import.form.stalwart',
  dovecot: 'admin.import.form.dovecot',
  unknown: 'admin.import.serverUnknown',
}

/** How long typing in the source server waits before it is asked what it is. */
const PROBE_DELAY_MS = 600

type Probe =
  | { status: 'idle' }
  | { status: 'probing'; key: string }
  | { status: 'done'; key: string; result: ImportProbe }
  | { status: 'failed'; key: string; unreachable: boolean }

const SECURITIES = ['tls', 'starttls', 'none'] as const

function probeKey(source: ServerEndpoint): string {
  return `${source.host.trim().toLowerCase()}|${source.port}|${source.tls}`
}

/**
 * Asks the source server what it is once its address is complete and has stopped changing; an answer
 * for an address since changed is dropped.
 */
function useSourceProbe(source: ServerEndpoint, open: boolean): Probe {
  const [probe, setProbe] = useState<Probe>({ status: 'idle' })
  const complete = open && endpointComplete(source)
  const key = complete ? probeKey(source) : ''
  const shownKey = probe.status === 'idle' ? '' : probe.key
  if (shownKey !== key) setProbe(key === '' ? { status: 'idle' } : { status: 'probing', key })

  useEffect(() => {
    if (key === '') return
    let current = true
    const [host = '', port = '', tls = ''] = key.split('|')
    const security = SECURITIES.find((item) => item === tls) ?? 'tls'
    const timer = window.setTimeout(() => {
      probeImport({ host, port: Number(port), tls: security })
        .then((result) => {
          if (current) setProbe({ status: 'done', key, result })
        })
        .catch((err: unknown) => {
          console.warn('Asking the source server what it is failed', err)
          if (current) setProbe({ status: 'failed', key, unreachable: err instanceof ApiError && err.code === 'source_unreachable' })
        })
    }, PROBE_DELAY_MS)
    return () => {
      current = false
      window.clearTimeout(timer)
    }
  }, [key])
  return probe
}

export function ImportSection() {
  const t = useT()
  const domain = useRouteDomain()
  const offlineReason = useOfflineReason()
  const jobs = useAdminLoad(listImports)
  const [starting, setStarting] = useState(false)
  const [stopping, setStopping] = useState(false)
  // The refresh button turns only for a refresh asked for, not for the timer's.
  const [asked, setAsked] = useState(false)
  if (asked && !jobs.loading) setAsked(false)

  // One import runs at a time on the server; this page shows the domain's latest.
  const job = jobs.data?.find((item) => item.domain === domain) ?? null
  const runningElsewhere = jobs.data?.some((item) => item.state === 'running' && item.domain !== domain) === true
  const running = job?.state === 'running'
  const { reload, loadedAt } = jobs

  useEffect(() => {
    if (!running) return
    const timer = window.setTimeout(reload, RUNNING_REFRESH_MS)
    return () => window.clearTimeout(timer)
  }, [running, loadedAt, reload])

  const error = jobs.error
  const startReason = running || runningElsewhere ? t('admin.import.alreadyRunning') : offlineReason

  return (
    <Page width="wide">
      <PageHeader title={t('admin.section.import')}>
        {domain !== null && !isNoServer(error) && (
          <UnavailableIf reason={startReason}>
            <Button type="button" onClick={() => setStarting(true)}>
              <ImportIcon data-icon="inline-start" />
              {t('admin.import.start')}
            </Button>
          </UnavailableIf>
        )}
      </PageHeader>

      {error !== null && <AdminLoadError error={error} fallback="admin.import.loadFailed" onRetry={reload} />}
      {jobs.data === null && jobs.error === null && <AdminListSkeleton rows={3} />}
      {jobs.data !== null && job === null && <EmptyLine>{t('admin.import.none')}</EmptyLine>}

      {job !== null && (
        <JobView
          job={job}
          loadedAt={loadedAt}
          loading={asked}
          onRefresh={() => {
            setAsked(true)
            reload()
          }}
          onStop={() => setStopping(true)}
        />
      )}

      {domain !== null && <StartDialog open={starting} domain={domain} onClose={() => setStarting(false)} onStarted={reload} />}
      <ConfirmDialog
        open={stopping}
        title={t('admin.import.stopTitle', { domain: job?.domain ?? '' })}
        confirm={t('admin.import.stop')}
        failed="admin.import.stopFailed"
        onConfirm={async () => {
          if (job === null) return
          try {
            await stopImport(job.id)
          } finally {
            // Ended meanwhile or not, the page catches up.
            reload()
          }
        }}
        onClose={() => setStopping(false)}
      />
    </Page>
  )
}

const COLUMNS =
  '@3xl:grid-cols-[minmax(0,1.6fr)_minmax(0,1.5fr)_5rem_minmax(0,1.4fr)_5.5rem_5rem_minmax(0,1.2fr)_5.5rem]'

function JobView({
  job,
  loadedAt,
  loading,
  onRefresh,
  onStop,
}: {
  job: ImportJob
  loadedAt: Date | null
  loading: boolean
  onRefresh: () => void
  onStop: () => void
}) {
  const t = useT()
  const offlineReason = useOfflineReason()
  const state = JOB_STATES[job.state]
  const ended = job.mailboxes.filter((mailbox) => mailbox.state !== 'waiting' && mailbox.state !== 'copying').length
  const failed = job.mailboxes.filter((mailbox) => mailbox.state === 'failed').length

  return (
    <>
      <section className="flex flex-col gap-3" aria-labelledby="import-job">
        <SectionHeading id="import-job" title={t('admin.import.latest')}>
          <RefreshButton loadedAt={loadedAt} loading={loading} onRefresh={onRefresh} />
          {job.state === 'running' && (
            <UnavailableIf reason={offlineReason}>
              <Button type="button" variant="outline" size="sm" className="text-destructive hover:text-destructive" onClick={onStop}>
                {t('admin.import.stopEllipsis')}
              </Button>
            </UnavailableIf>
          )}
        </SectionHeading>
        <p className="flex flex-wrap items-center gap-x-3 gap-y-1 text-sm text-muted-foreground">
          <StatusBadge tone={state.tone} icon={job.state === 'running' ? <LoaderCircleIcon className="motion-safe:animate-spin" /> : undefined}>
            {t(state.key)}
          </StatusBadge>
          <span className="tabular-nums">
            {t('admin.import.mailboxesEnded', { done: formatCount(ended), total: formatCount(job.mailboxes.length) })}
            {failed > 0 && <span className="text-destructive"> · {t('admin.import.failedCount', { count: failed })}</span>}
          </span>
          <span>
            {t('admin.import.started')} <Time at={job.startedAt} />
          </span>
          {job.finishedAt !== null && (
            <span>
              {t('admin.import.ended')} <Time at={job.finishedAt} />
            </span>
          )}
        </p>
        <DataTable
          label={t('admin.import.mailboxes')}
          columns={COLUMNS}
          heads={[
            t('admin.address'),
            t('admin.status'),
            t('admin.import.folders'),
            t('admin.import.messages'),
            t('admin.import.copied'),
            t('admin.import.contacts'),
            t('admin.import.filters'),
            t('admin.password'),
          ]}
        >
          {job.mailboxes.map((mailbox) => (
            <MailboxRow key={mailbox.address} mailbox={mailbox} />
          ))}
        </DataTable>
      </section>
      {job.state !== 'running' && job.resetPasswords.length > 0 && <ResetList domain={job.domain} addresses={job.resetPasswords} />}
    </>
  )
}

/** "300 of 1,200", or a dash before anything is known. */
function OfWhole({ done, total, known }: { done: number; total: number; known: boolean }) {
  const t = useT()
  if (!known) return <span className="text-muted-foreground">–</span>
  return <span className="tabular-nums">{t('admin.import.of', { done: formatCount(done), total: formatCount(total) })}</span>
}

function MailboxRow({ mailbox }: { mailbox: ImportMailbox }) {
  const t = useT()
  const state = MAILBOX_STATES[mailbox.state]
  const reached = mailbox.state !== 'waiting' || mailbox.folders > 0
  const done = mailbox.copied + mailbox.skipped
  const share = mailbox.messages > 0 ? Math.min(1, done / mailbox.messages) : mailbox.state === 'done' ? 1 : 0
  const failure = mailbox.error === FILTERS_FAILED ? null : mailbox.error
  const errorKey = failure === null ? undefined : ERRORS[failure]

  return (
    <DataRow columns={COLUMNS}>
      <DataCell kind="main">
        <span className="font-medium break-all">{mailbox.address}</span>
      </DataCell>
      <DataCell label={t('admin.status')}>
        <span className="flex flex-col items-start gap-1">
          <StatusBadge tone={state.tone} icon={mailbox.state === 'copying' ? <LoaderCircleIcon className="motion-safe:animate-spin" /> : undefined}>
            {t(state.key)}
          </StatusBadge>
          {failure !== null && (
            <span className="text-xs break-words">{errorKey === undefined ? t('admin.import.error.unknown') : t(errorKey)}</span>
          )}
        </span>
      </DataCell>
      <DataCell label={t('admin.import.folders')}>
        <OfWhole done={mailbox.foldersDone} total={mailbox.folders} known={reached} />
      </DataCell>
      <DataCell label={t('admin.import.messages')}>
        <span className="flex flex-col gap-1.5">
          <OfWhole done={done} total={mailbox.messages} known={reached} />
          {reached && mailbox.messages > 0 && (
            <div
              role="progressbar"
              aria-label={t('admin.import.progressFor', { address: mailbox.address })}
              aria-valuemin={0}
              aria-valuemax={mailbox.messages}
              aria-valuenow={Math.min(done, mailbox.messages)}
              className="h-1.5 w-full max-w-40 overflow-hidden rounded-full bg-muted"
            >
              <div
                className={cn('h-full rounded-full transition-[width] duration-(--motion-fast) ease-motion', mailbox.state === 'failed' ? 'bg-destructive' : 'bg-primary')}
                style={{ width: `${share * 100}%` }}
              />
            </div>
          )}
        </span>
      </DataCell>
      <DataCell label={t('admin.import.copied')}>
        {reached ? (
          <span className="flex flex-col tabular-nums">
            <span>{formatCount(mailbox.copied)}</span>
            {mailbox.skipped > 0 && (
              <span className="text-xs text-muted-foreground">{t('admin.import.skipped', { count: mailbox.skipped, shown: formatCount(mailbox.skipped) })}</span>
            )}
          </span>
        ) : (
          <span className="text-muted-foreground">–</span>
        )}
      </DataCell>
      <DataCell label={t('admin.import.contacts')}>
        {mailbox.contacts === null ? <span className="text-muted-foreground">–</span> : <span className="tabular-nums">{formatCount(mailbox.contacts)}</span>}
      </DataCell>
      <DataCell label={t('admin.import.filters')}>
        <FiltersCell mailbox={mailbox} />
      </DataCell>
      <DataCell label={t('admin.password')}>
        {mailbox.password === 'kept' ? (
          <StatusBadge tone="neutral">{t('admin.import.password.kept')}</StatusBadge>
        ) : mailbox.password === 'reset' ? (
          <StatusBadge tone="warning">{t('admin.import.password.reset')}</StatusBadge>
        ) : (
          <span className="text-muted-foreground">–</span>
        )}
      </DataCell>
    </DataRow>
  )
}

/** The Sieve scripts now here, the ones refused, or why none were copied. */
function FiltersCell({ mailbox }: { mailbox: ImportMailbox }) {
  const t = useT()
  if (mailbox.error === FILTERS_FAILED) {
    return <span className="text-xs break-words text-destructive">{t('admin.import.error.filtersFailed')}</span>
  }
  return (
    <span className="flex min-w-0 flex-col">
      {mailbox.filters === null ? <span className="text-muted-foreground">–</span> : <span className="tabular-nums">{formatCount(mailbox.filters)}</span>}
      {mailbox.filtersRefused.length > 0 && (
        <span className="text-xs break-words text-destructive">
          {t('admin.import.filtersRefused', { names: mailbox.filtersRefused.join(', ') })}
        </span>
      )}
    </span>
  )
}

/** The mailboxes given a new password, each linked to its panel on the Mailboxes page. */
function ResetList({ domain, addresses }: { domain: string; addresses: string[] }) {
  const t = useT()
  return (
    <section className="flex flex-col gap-3" aria-labelledby="import-reset">
      <SectionHeading id="import-reset" title={t('admin.import.resetTitle')} count={formatCount(addresses.length)} />
      <ul className="flex flex-col divide-y overflow-hidden rounded-lg border text-sm">
        {addresses.map((address) => {
          return (
            <li key={address}>
              <Link
                to={`${domainPath(domain, 'mailboxes')}?mailbox=${encodeURIComponent(address)}`}
                className="flex min-h-10 items-center justify-between gap-3 px-3 py-2 outline-none hover:bg-muted/40 focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset pointer-coarse:min-h-11"
              >
                <span className="min-w-0 font-medium break-all">{address}</span>
                <ChevronRightIcon aria-hidden="true" className="size-4 shrink-0 text-muted-foreground rtl:-scale-x-100" />
              </Link>
            </li>
          )
        })}
      </ul>
    </section>
  )
}

type LoginKind = 'master' | 'per_mailbox'

interface MailboxPassword {
  key: number
  name: string
  password: string
}

/** Where an error is shown: next to a field, or above the form. */
type ErrorAt = 'source' | 'sieve' | 'user' | 'password' | 'mailboxes' | 'passwords' | 'contacts' | 'form'

/** The server's `field` names, to the part of the form that shows them. */
function errorAt(field: string | undefined): ErrorAt {
  if (field?.startsWith('source.sieve.')) return 'sieve'
  if (field?.startsWith('source.')) return 'source'
  if (field === 'login.user') return 'user'
  if (field === 'login.password') return 'password'
  if (field === 'login.mailboxes') return 'mailboxes'
  if (field === 'login.passwords') return 'passwords'
  if (field === 'contacts') return 'contacts'
  return 'form'
}

/**
 * The addresses in a pasted list: split on lines, commas and spaces, a bare name completed with the
 * domain, repeats dropped.
 */
function parseMailboxes(text: string, domain: string): string[] {
  const seen = new Set<string>()
  for (const item of text.split(/[\s,;]+/)) {
    const word = item.trim().toLowerCase()
    if (word === '') continue
    seen.add(word.includes('@') ? word : `${word}@${domain}`)
  }
  return [...seen]
}

function validContacts(text: string): boolean {
  try {
    const url = new URL(text)
    return url.protocol === 'https:' || url.protocol === 'http:'
  } catch (err) {
    console.debug('Not a contacts address', err)
    return false
  }
}

/** The element an error about `at` moves focus to. */
function fieldId(id: string, at: ErrorAt): string {
  if (at === 'source') return `${id}-source-host`
  if (at === 'sieve') return `${id}-sieve-host`
  if (at === 'passwords') return `${id}-row-0-name`
  if (at === 'form') return `${id}-form-error`
  return `${id}-${at}`
}

function FieldError({ id, text }: { id: string; text: string | null }) {
  if (text === null) return null
  return (
    <p id={id} role="alert" className="text-sm text-destructive">
      {text}
    </p>
  )
}

function StartDialog({ open, domain, onClose, onStarted }: { open: boolean; domain: string; onClose: () => void; onStarted: () => void }) {
  const t = useT()
  const id = useId()
  const notify = useNotify()
  const [source, setSource] = useState<ServerEndpoint>(emptyEndpoint('imap'))
  const [sieveOpen, setSieveOpen] = useState(false)
  const [sieve, setSieve] = useState<ServerEndpoint>(emptySieve())
  const [kind, setKind] = useState<LoginKind>('master')
  const [user, setUser] = useState('')
  const [password, setPassword] = useState('')
  const [form, setForm] = useState<ImportForm>('target%master')
  const [list, setList] = useState('')
  const [rows, setRows] = useState<MailboxPassword[]>([{ key: 0, name: '', password: '' }])
  const [nextKey, setNextKey] = useState(1)
  const [contacts, setContacts] = useState('')
  const [contactsTouched, setContactsTouched] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<{ at: ErrorAt; text: string } | null>(null)
  const mailboxes = parseMailboxes(list, domain)
  const probe = useSourceProbe(source, open)
  // Asked only when the source can't be told: its answer is unknown, or it couldn't be asked.
  const askKind = (probe.status === 'done' && probe.result.server === 'unknown') || probe.status === 'failed'
  const contactsUnavailable = kind === 'master' && askKind && form === 'authzid'

  // The contacts address the source publishes fills the field, unless one was typed.
  const [filledFrom, setFilledFrom] = useState('')
  if (probe.status === 'done' && probe.key !== filledFrom) {
    setFilledFrom(probe.key)
    if (!contactsTouched && probe.result.contacts !== null) setContacts(probe.result.contacts)
  }

  /** Forgets everything typed, the passwords first of all. */
  function reset() {
    setSource(emptyEndpoint('imap'))
    setSieveOpen(false)
    setSieve(emptySieve())
    setKind('master')
    setUser('')
    setPassword('')
    setForm('target%master')
    setList('')
    setRows([{ key: 0, name: '', password: '' }])
    setNextKey(1)
    setContacts('')
    setContactsTouched(false)
    setFilledFrom('')
    setError(null)
  }

  function fail(at: ErrorAt, text: string) {
    setError({ at, text })
    if (at === 'sieve') setSieveOpen(true)
    // To the field the error is about, once the error is showing beside it.
    requestAnimationFrame(() => document.getElementById(fieldId(id, at))?.focus())
  }

  function clearError(at: ErrorAt) {
    if (error?.at === at || error?.at === 'form') setError(null)
  }

  function close() {
    reset()
    onClose()
  }

  /** The request, or null when something in the form is wrong (said beside it). */
  function request() {
    if (!endpointComplete(source)) {
      fail('source', t('admin.import.sourceIncomplete'))
      return null
    }
    // Closed, or opened and left without a host: the server looks for it on its own.
    const sieveGiven = sieveOpen && sieve.host.trim() !== ''
    if (sieveGiven && !endpointComplete(sieve)) {
      fail('sieve', t('admin.import.sourceIncomplete'))
      return null
    }
    const typedContacts = contacts.trim()
    if (!contactsUnavailable && typedContacts !== '' && !validContacts(typedContacts)) {
      fail('contacts', t('admin.import.contactsInvalid'))
      return null
    }
    const base = {
      source: { ...source, host: source.host.trim(), ...(sieveGiven ? { sieve: { ...sieve, host: sieve.host.trim() } } : {}) },
      domain, ...(typedContacts !== '' && !contactsUnavailable ? { contacts: typedContacts } : {}) }
    if (kind === 'master') {
      if (user.trim() === '') {
        fail('user', t('admin.import.userNeeded'))
        return null
      }
      if (password === '') {
        fail('password', t('admin.import.passwordNeeded'))
        return null
      }
      const elsewhere = mailboxes.filter((address) => !address.endsWith(`@${domain}`) || !LOCAL_PART.test(address.slice(0, -domain.length - 1)))
      if (elsewhere.length > 0) {
        fail('mailboxes', t('admin.import.notAtDomain', { domain, addresses: elsewhere.slice(0, 3).join(', ') }))
        return null
      }
      if (mailboxes.length === 0) {
        fail('mailboxes', t('admin.import.mailboxesNeeded'))
        return null
      }
      if (mailboxes.length > MAX_MAILBOXES) {
        fail('mailboxes', t('admin.import.tooMany', { max: formatCount(MAX_MAILBOXES) }))
        return null
      }
      // A source that was told apart signs in the way the server reads from it.
      return { ...base, login: { kind: 'master' as const, user: user.trim(), password, form: askKind ? form : ('auto' as const), mailboxes } }
    }
    const passwords: Record<string, string> = {}
    for (const row of rows) {
      const name = row.name.trim().toLowerCase()
      if (!LOCAL_PART.test(name) || name.length > 64) {
        fail('passwords', t('admin.invitations.invalidName'))
        return null
      }
      const address = `${name}@${domain}`
      if (address in passwords) {
        fail('passwords', t('admin.import.listedTwice', { address }))
        return null
      }
      if (row.password === '') {
        fail('passwords', t('admin.import.rowPasswordNeeded', { address }))
        return null
      }
      passwords[address] = row.password
    }
    if (rows.length > MAX_MAILBOXES) {
      fail('passwords', t('admin.import.tooMany', { max: formatCount(MAX_MAILBOXES) }))
      return null
    }
    return { ...base, login: { kind: 'per_mailbox' as const, passwords } }
  }

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const body = request()
    if (body === null) return
    const startedAt = Date.now()
    setError(null)
    setBusy(true)
    try {
      await startImport(body)
      close()
      onStarted()
    } catch (err) {
      if (err instanceof ApiError && err.code === 'import_running') {
        // Someone else started one meanwhile: that one shows instead.
        notify({ tone: 'neutral', text: t('admin.import.alreadyRunning'), startedAt })
        close()
        onStarted()
        return
      }
      const at = err instanceof ApiError && err.code === 'invalid_request' ? errorAt(err.field) : 'form'
      fail(at, adminErrorText(err, 'admin.import.startFailed'))
    } finally {
      setBusy(false)
    }
  }

  const described = (at: ErrorAt) => (error?.at === at ? `${id}-${at}-error` : undefined)

  const kinds: Array<{ value: LoginKind; label: string }> = [
    { value: 'master', label: t('admin.import.kind.master') },
    { value: 'per_mailbox', label: t('admin.import.kind.perMailbox') },
  ]
  const serverFact =
    probe.status === 'idle'
      ? null
      : probe.status === 'probing'
        ? t('admin.import.probing')
        : probe.status === 'failed'
          ? probe.unreachable
            ? t('admin.import.sourceUnreachable')
            : t('admin.import.serverUnknown')
          : t(SERVER_NAMES[probe.result.server])

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next && !busy) close()
      }}
    >
      <DialogContent className="sm:max-w-xl">
        <DialogHeader>
          <DialogTitle>{t('admin.import.startTitle')}</DialogTitle>
        </DialogHeader>
        <form id={`${id}-form`} noValidate className="flex max-h-[70dvh] flex-col gap-5 overflow-y-auto px-0.5" onSubmit={(event) => void handleSubmit(event)}>
          {error?.at === 'form' && (
            <Notice tone="danger" id={`${id}-form-error`} tabIndex={-1}>
              {error.text}
            </Notice>
          )}

          <div className="flex flex-col gap-1.5">
            <EndpointFields
              id={`${id}-source`}
              part="imap"
              legend={t('admin.import.source')}
              value={source}
              disabled={busy}
              invalid={error?.at === 'source'}
              describedBy={`${id}-source-error`}
              onChange={(next) => {
                setSource(next)
                clearError('source')
              }}
            />
            <FieldError id={`${id}-source-error`} text={error?.at === 'source' ? error.text : null} />
            {serverFact !== null && (
              <Facts
                className="mt-1"
                items={[
                  {
                    label: t('admin.import.server'),
                    value: (
                      <span role="status" className="inline-flex items-center gap-1.5">
                        {probe.status === 'probing' && <LoaderCircleIcon aria-hidden="true" className="size-3.5 motion-safe:animate-spin" />}
                        {serverFact}
                      </span>
                    ),
                  },
                  ...(probe.status === 'done'
                    ? [{ label: t('admin.import.filters'), value: probe.result.sieve ? t('admin.import.filtersFound') : t('admin.import.filtersNotFound') }]
                    : []),
                ]}
              />
            )}
          </div>

          <Collapsible open={sieveOpen} onOpenChange={setSieveOpen} className="flex flex-col gap-1.5">
            <CollapsibleTrigger
              render={
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  disabled={busy}
                  className="-ms-2 self-start [&[data-panel-open]>svg]:rotate-90 rtl:[&[data-panel-open]>svg]:-rotate-90"
                />
              }
            >
              <ChevronRightIcon className="transition-transform duration-(--motion-fast) ease-motion rtl:-scale-x-100" />
              {t('admin.import.sieveAddress')}
              <span className="font-normal text-muted-foreground">{t('admin.import.optional')}</span>
            </CollapsibleTrigger>
            <CollapsibleContent className="flex flex-col gap-1.5">
              <EndpointFields
                id={`${id}-sieve`}
                part="sieve"
                legend={t('admin.import.sieveAddress')}
                legendHidden
                value={sieve}
                disabled={busy}
                invalid={error?.at === 'sieve'}
                describedBy={`${id}-sieve-error`}
                onChange={(next) => {
                  setSieve(next)
                  clearError('sieve')
                }}
              />
              <FieldError id={`${id}-sieve-error`} text={error?.at === 'sieve' ? error.text : null} />
            </CollapsibleContent>
          </Collapsible>

          <fieldset className="flex min-w-0 flex-col gap-3" disabled={busy}>
            <legend className="mb-1.5 text-sm font-medium">{t('admin.import.signIn')}</legend>
            <div role="radiogroup" aria-label={t('admin.import.signIn')} className="grid w-full gap-0.5 rounded-lg bg-muted p-0.5 sm:inline-flex sm:w-fit">
              {kinds.map((choice) => {
                const checked = kind === choice.value
                return (
                  <Button
                    key={choice.value}
                    type="button"
                    size="sm"
                    variant="ghost"
                    role="radio"
                    aria-checked={checked}
                    className={cn(
                      'justify-start text-muted-foreground hover:text-foreground sm:justify-center',
                      checked && 'bg-background text-foreground shadow-sm ring-1 ring-foreground/10 hover:bg-background dark:bg-foreground/15 dark:hover:bg-foreground/15',
                    )}
                    onClick={() => {
                      setKind(choice.value)
                      setError(null)
                    }}
                  >
                    {choice.label}
                  </Button>
                )
              })}
            </div>

            {kind === 'master' ? (
              <>
                <div className="grid gap-3 sm:grid-cols-2">
                  <div className="flex min-w-0 flex-col gap-1.5">
                    <Label htmlFor={`${id}-user`}>{t('admin.import.user')}</Label>
                    <Input
                      id={`${id}-user`}
                      dir="ltr"
                      autoComplete="off"
                      autoCapitalize="none"
                      spellCheck={false}
                      value={user}
                      aria-invalid={error?.at === 'user' || undefined}
                      aria-describedby={described('user')}
                      onChange={(event) => {
                        setUser(event.target.value)
                        clearError('user')
                      }}
                    />
                    <FieldError id={`${id}-user-error`} text={error?.at === 'user' ? error.text : null} />
                  </div>
                  <div className="flex min-w-0 flex-col gap-1.5">
                    <Label htmlFor={`${id}-password`}>{t('admin.password')}</Label>
                    <Input
                      id={`${id}-password`}
                      type="password"
                      dir="ltr"
                      autoComplete="off"
                      value={password}
                      aria-invalid={error?.at === 'password' || undefined}
                      aria-describedby={described('password')}
                      onChange={(event) => {
                        setPassword(event.target.value)
                        clearError('password')
                      }}
                    />
                    <FieldError id={`${id}-password-error`} text={error?.at === 'password' ? error.text : null} />
                  </div>
                </div>
                {askKind && (
                  <div className="flex flex-col gap-1.5">
                    <span id={`${id}-kind`} className="text-sm font-medium">
                      {t('admin.import.serverKind')}
                    </span>
                    <div role="radiogroup" aria-labelledby={`${id}-kind`} className="grid w-full gap-0.5 rounded-lg bg-muted p-0.5 sm:inline-flex sm:w-fit">
                      {KINDS.map((choice) => {
                        const checked = form === choice.value
                        return (
                          <Button
                            key={choice.value}
                            type="button"
                            size="sm"
                            variant="ghost"
                            role="radio"
                            aria-checked={checked}
                            className={cn(
                              'justify-start text-muted-foreground hover:text-foreground sm:justify-center',
                              checked && 'bg-background text-foreground shadow-sm ring-1 ring-foreground/10 hover:bg-background dark:bg-foreground/15 dark:hover:bg-foreground/15',
                            )}
                            onClick={() => setForm(choice.value)}
                          >
                            {t(choice.label)}
                          </Button>
                        )
                      })}
                    </div>
                  </div>
                )}
                <div className="flex flex-col gap-1.5">
                  <div className="flex items-baseline justify-between gap-3">
                    <Label htmlFor={`${id}-mailboxes`}>{t('admin.import.mailboxes')}</Label>
                    <span className="text-xs text-muted-foreground tabular-nums" aria-live="polite">
                      {t('admin.import.mailboxCount', { count: mailboxes.length, shown: formatCount(mailboxes.length) })}
                    </span>
                  </div>
                  <Textarea
                    id={`${id}-mailboxes`}
                    dir="ltr"
                    rows={4}
                    autoComplete="off"
                    autoCapitalize="none"
                    spellCheck={false}
                    className="max-h-48 font-mono text-xs"
                    value={list}
                    aria-invalid={error?.at === 'mailboxes' || undefined}
                    aria-describedby={[`${id}-mailboxes-hint`, described('mailboxes')].filter(Boolean).join(' ')}
                    onChange={(event) => {
                      setList(event.target.value)
                      clearError('mailboxes')
                    }}
                  />
                  <p id={`${id}-mailboxes-hint`} className="text-xs text-muted-foreground">
                    {t('admin.import.mailboxesHint')}
                  </p>
                  <FieldError id={`${id}-mailboxes-error`} text={error?.at === 'mailboxes' ? error.text : null} />
                </div>
              </>
            ) : (
              <div className="flex flex-col gap-2">
                <div role="group" aria-label={t('admin.import.mailboxes')} className="flex flex-col gap-3 sm:gap-2">
                  <div aria-hidden="true" className="hidden grid-cols-[minmax(0,1.2fr)_minmax(0,1fr)_2rem] gap-2 text-xs text-muted-foreground sm:grid">
                    <span>{t('admin.address')}</span>
                    <span>{t('admin.password')}</span>
                  </div>
                  {rows.map((row, index) => (
                    <div key={row.key} className="grid grid-cols-[minmax(0,1fr)_auto] gap-2 sm:grid-cols-[minmax(0,1.2fr)_minmax(0,1fr)_auto]">
                      <div className="flex min-w-0 items-center gap-1.5">
                        <Input
                          id={`${id}-row-${index}-name`}
                          dir="ltr"
                          aria-label={t('admin.import.rowAddress', { number: index + 1 })}
                          autoComplete="off"
                          autoCapitalize="none"
                          spellCheck={false}
                          placeholder={t('admin.address')}
                          className="min-w-20 flex-1 sm:placeholder:text-transparent"
                          value={row.name}
                          aria-invalid={error?.at === 'passwords' || undefined}
                          aria-describedby={described('passwords')}
                          onChange={(event) => {
                            const name = event.target.value
                            setRows((previous) => previous.map((item) => (item.key === row.key ? { ...item, name } : item)))
                            clearError('passwords')
                          }}
                        />
                        <span dir="ltr" className="max-w-40 truncate text-sm text-muted-foreground" title={`@${domain}`}>
                          @{domain}
                        </span>
                      </div>
                      <Input
                        type="password"
                        dir="ltr"
                        aria-label={t('admin.import.rowPassword', { number: index + 1 })}
                        autoComplete="off"
                        placeholder={t('admin.password')}
                        className="order-3 col-span-2 sm:order-none sm:col-span-1 sm:placeholder:text-transparent"
                        value={row.password}
                        aria-invalid={error?.at === 'passwords' || undefined}
                        aria-describedby={described('passwords')}
                        onChange={(event) => {
                          const value = event.target.value
                          setRows((previous) => previous.map((item) => (item.key === row.key ? { ...item, password: value } : item)))
                          clearError('passwords')
                        }}
                      />
                      {rows.length > 1 ? (
                        <Button
                          type="button"
                          variant="ghost"
                          size="icon"
                          className="pointer-coarse:size-11"
                          aria-label={t('admin.import.removeRow', { number: index + 1 })}
                          onClick={() => setRows((previous) => previous.filter((item) => item.key !== row.key))}
                        >
                          <XIcon />
                        </Button>
                      ) : (
                        <Unavailable reason={t('admin.import.lastRow')}>
                          <Button type="button" variant="ghost" size="icon" className="pointer-coarse:size-11" aria-label={t('admin.import.removeRow', { number: 1 })}>
                            <XIcon />
                          </Button>
                        </Unavailable>
                      )}
                    </div>
                  ))}
                </div>
                <FieldError id={`${id}-passwords-error`} text={error?.at === 'passwords' ? error.text : null} />
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  className="w-fit"
                  disabled={rows.length >= MAX_MAILBOXES}
                  onClick={() => {
                    setRows((previous) => [...previous, { key: nextKey, name: '', password: '' }])
                    setNextKey((value) => value + 1)
                  }}
                >
                  <PlusIcon data-icon="inline-start" />
                  {t('admin.import.addRow')}
                </Button>
              </div>
            )}
          </fieldset>

          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${id}-contacts`}>
              {t('admin.import.contactsAddress')}
              <span className="font-normal text-muted-foreground">{t('admin.import.optional')}</span>
            </Label>
            <Input
              id={`${id}-contacts`}
              type="url"
              dir="ltr"
              inputMode="url"
              autoComplete="off"
              autoCapitalize="none"
              spellCheck={false}
              value={contactsUnavailable ? '' : contacts}
              disabled={busy || contactsUnavailable}
              aria-invalid={error?.at === 'contacts' || undefined}
              aria-describedby={contactsUnavailable ? `${id}-contacts-reason` : described('contacts')}
              onChange={(event) => {
                setContacts(event.target.value)
                setContactsTouched(true)
                clearError('contacts')
              }}
            />
            {contactsUnavailable && (
              <p id={`${id}-contacts-reason`} className="text-xs text-muted-foreground">
                {t('admin.import.contactsNotWithKind')}
              </p>
            )}
            <FieldError id={`${id}-contacts-error`} text={error?.at === 'contacts' ? error.text : null} />
          </div>
        </form>
        <DialogFooter>
          <CancelButton disabled={busy} />
          <Button type="submit" form={`${id}-form`} disabled={busy}>
            {busy ? t('admin.import.starting') : t('admin.import.startButton')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
