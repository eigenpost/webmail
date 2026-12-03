/**
 * A domain's Import mail page: copies the domain's mailboxes from another IMAP server into the one
 * Imapio runs. An import starts from a wizard: the old server, asked on Next what it is (Stalwart,
 * Dovecot) and whether it has filters and contacts; how to sign in there, as its administrator or with
 * each mailbox's own password, asking the server type only when it couldn't be told; the mailboxes; the
 * contacts and filters (optional, filled from what was found); then a review and Start. The wizard opens
 * in a dialog from Import mail (no job yet) or New import, starting from what was typed last time; the
 * page shows the latest job, one row per mailbox. The server
 * sends no progress of its own, so while a job runs the page asks again every few seconds and stops once
 * it has ended. Mailboxes given a new password are listed at the end, each linked to its panel, where
 * the password is set. Passwords typed here go in the request and nowhere else. The source's ManageSieve
 * server is optional: left closed, the server looks for it on the IMAP host.
 */
import { useEffect, useId, useState, type ReactNode } from 'react'
import { Link } from 'react-router'
import { ChevronRightIcon, ImportIcon, LoaderCircleIcon, PlusIcon, XIcon } from 'lucide-react'
import { ApiError, listImports, probeImport, startImport, stopImport } from '@imapio/api'
import type { ImportForm, ImportJob, ImportJobState, ImportMailbox, ImportMailboxState, ImportProbe, ImportRequest, ServerEndpoint } from '@imapio/api/types'
import { Button } from '@imapio/ui/components/button'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@imapio/ui/components/collapsible'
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
  ConfirmDialog,
  Facts,
  Page,
  PageHeader,
  SectionHeading,
  Segmented,
  StatusBadge,
  Time,
  type StatusTone,
} from '@/sections/admin-shared'
import { DataCell, DataRow, DataTable, RefreshButton } from '@/data-table'
import { Wizard, WizardActions, WizardDialog, type WizardMarks } from '@/wizard'
import { EndpointFields } from '@/server-fields'
import { emptyEndpoint, endpointComplete, endpointPortValid } from '@/server-endpoint'
import { adminErrorText, useAdminLoad } from '@/use-admin'
import { domainPath, useRouteDomain } from '@/domains-state'
import { useOfflineReason } from '@/offline'
import { formatCount } from '@/format'
import { useT, type TranslationKey } from '@/i18n'
import { FRAME } from '@/frame'

/** How often a running job is asked for again. */
const RUNNING_REFRESH_MS = 5000

/** The most addresses one import takes. */
const MAX_MAILBOXES = 1000

/** The addresses Review lists before "and N more". */
const REVIEW_ADDRESSES = 10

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

type Probe =
  | { status: 'idle' }
  | { status: 'probing'; key: string }
  | { status: 'done'; key: string; result: ImportProbe }
  | { status: 'failed'; key: string; unreachable: boolean; reason: string }

function probeKey(source: ServerEndpoint): string {
  return `${source.host.trim().toLowerCase()}|${source.port}|${source.tls}`
}

/** What was typed last time for a domain, passwords never, so a new import starts from it. Kept for this tab. */
interface Remembered {
  source: ServerEndpoint
  sieve: ServerEndpoint | null
  kind: LoginKind
  user: string
  form: ImportForm | null
  list: string
  names: string[]
  contacts: string
}

const REMEMBERED_KEY = 'imapio-admin-import:'

function recall(domain: string): Remembered | undefined {
  try {
    const kept = sessionStorage.getItem(REMEMBERED_KEY + domain)
    return kept === null ? undefined : (JSON.parse(kept) as Remembered)
  } catch (err) {
    console.warn("Couldn't read the last import's settings", err)
    return undefined
  }
}

function keep(domain: string, value: Remembered) {
  try {
    sessionStorage.setItem(REMEMBERED_KEY + domain, JSON.stringify(value))
  } catch (err) {
    console.warn("Couldn't keep the import's settings", err)
  }
}

export function ImportSection() {
  const t = useT()
  const domain = useRouteDomain()
  const offlineReason = useOfflineReason()
  const jobs = useAdminLoad(listImports)
  // The wizard's dialog; each opening starts afresh from what was typed last time.
  const [starting, setStarting] = useState(false)
  const [round, setRound] = useState(0)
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
  const opener = (label: string) => (
    <UnavailableIf reason={startReason}>
      <Button
        type="button"
        onClick={() => {
          setRound((value) => value + 1)
          setStarting(true)
        }}
      >
        <ImportIcon data-icon="inline-start" />
        {label}
      </Button>
    </UnavailableIf>
  )

  return (
    <Page width="wide">
      <PageHeader title={t('admin.section.import')}>{job !== null && opener(t('admin.import.new'))}</PageHeader>

      {error !== null && <AdminLoadError error={error} fallback="admin.import.loadFailed" onRetry={reload} />}
      {jobs.data === null && jobs.error === null && <AdminListSkeleton rows={3} />}

      {jobs.data !== null && job === null && domain !== null && (
        <div className="flex flex-col items-center gap-3 rounded-xl border border-dashed px-3 py-8 text-center">
          <p className="text-sm text-muted-foreground">{t('admin.import.noneYet')}</p>
          {opener(t('admin.section.import'))}
        </div>
      )}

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

      {domain !== null && (
        <StartWizard
          key={round}
          open={starting}
          domain={domain}
          last={job}
          startReason={startReason}
          onClose={() => setStarting(false)}
          onStarted={() => {
            setStarting(false)
            reload()
          }}
        />
      )}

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
      <ul className={`${FRAME} flex flex-col divide-y text-sm`}>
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
type ErrorAt = 'source' | 'sieve' | 'kind' | 'user' | 'password' | 'mailboxes' | 'passwords' | 'contacts' | 'form'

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
function fieldElement(id: string, at: ErrorAt): HTMLElement | null {
  // The server type is a radio group named by its label: its first choice takes focus.
  if (at === 'kind') return document.querySelector<HTMLElement>(`[aria-labelledby="${id}-kind"] [role=radio]`)
  return document.getElementById(fieldId(id, at))
}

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

const STEPS = ['source', 'signIn', 'mailboxes', 'extras', 'review'] as const
type StepId = (typeof STEPS)[number]

const STEP_LABELS: Record<StepId, TranslationKey> = {
  source: 'admin.import.step.source',
  signIn: 'admin.import.step.signIn',
  mailboxes: 'admin.import.step.mailboxes',
  extras: 'admin.import.step.extras',
  review: 'admin.import.step.review',
}

/** The step that shows the field an error is about. */
const STEP_OF: Record<ErrorAt, StepId> = {
  source: 'source',
  sieve: 'extras',
  kind: 'signIn',
  user: 'signIn',
  password: 'signIn',
  mailboxes: 'mailboxes',
  passwords: 'mailboxes',
  contacts: 'extras',
  form: 'review',
}

/**
 * Starting an import, one step at a time: the old server (asked what it is on Next), how to sign in
 * there, the mailboxes, the contacts and filters (optional, filled from what the server said), then a
 * review and Start. It starts from what was typed last time for the domain, passwords never.
 */
function StartWizard({
  open,
  domain,
  last,
  startReason,
  onClose,
  onStarted,
}: {
  open: boolean
  domain: string
  /** The domain's latest job, whose mailboxes fill the list when nothing was typed here before. */
  last: ImportJob | null
  /** Why Start can't be used now. */
  startReason: string | undefined
  onClose: () => void
  onStarted: () => void
}) {
  const t = useT()
  const id = useId()
  const notify = useNotify()
  const before = recall(domain)
  const [source, setSource] = useState<ServerEndpoint>(before?.source ?? emptyEndpoint('imap'))
  const [sieveOpen, setSieveOpen] = useState(before?.sieve != null)
  const [sieve, setSieve] = useState<ServerEndpoint>(before?.sieve ?? emptySieve())
  const [kind, setKind] = useState<LoginKind>(before?.kind ?? 'master')
  const [user, setUser] = useState(before?.user ?? '')
  const [password, setPassword] = useState('')
  // Never assumed: asked only when the server can't be told, and then chosen by the person.
  const [form, setForm] = useState<ImportForm | null>(before?.form ?? null)
  const [list, setList] = useState(before?.list ?? (last?.mailboxes.map((mailbox) => mailbox.address).join('\n') ?? ''))
  const [rows, setRows] = useState<MailboxPassword[]>(() =>
    (before?.names.length ? before.names : ['']).map((name, key) => ({ key, name, password: '' })),
  )
  const [nextKey, setNextKey] = useState(rows.length)
  const [contacts, setContacts] = useState(before?.contacts ?? '')
  const [contactsTouched, setContactsTouched] = useState((before?.contacts ?? '') !== '')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<{ at: ErrorAt; text: string } | null>(null)
  const [stepId, setStepId] = useState<StepId>('source')
  const [marks, setMarks] = useState<WizardMarks>({})
  const [probe, setProbe] = useState<Probe>({ status: 'idle' })
  const mailboxes = parseMailboxes(list, domain)
  const current = STEPS.indexOf(stepId)

  // The probe answers for the address it was asked about; a changed address asks again.
  const probed = probe.status !== 'idle' && probe.key === probeKey(source) ? probe : ({ status: 'idle' } as const)
  // Asked only when the source can't be told: its answer is unknown, or it couldn't be asked.
  const askKind = (probed.status === 'done' && probed.result.server === 'unknown') || probed.status === 'failed'
  const contactsUnavailable = kind === 'master' && askKind && form === 'authzid'
  // A skipped step counts for nothing until it is passed with Next again.
  const extrasSkipped = marks.extras === 'skipped'
  // Closed, or opened and left without a host: the server looks for it on its own.
  const sieveGiven = !extrasSkipped && sieveOpen && sieve.host.trim() !== ''
  const contactsGiven = !extrasSkipped && !contactsUnavailable && contacts.trim() !== ''
  // The addresses the import copies, either way of signing in.
  const addresses = kind === 'master' ? mailboxes : rows.map((row) => `${row.name.trim().toLowerCase()}@${domain}`)

  function go(step: StepId) {
    setStepId(step)
  }

  function fail(at: ErrorAt, text: string) {
    setError({ at, text })
    if (at === 'sieve') setSieveOpen(true)
    go(STEP_OF[at])
    // To the field the error is about, once its step is showing.
    requestAnimationFrame(() => fieldElement(id, at)?.focus())
  }

  function clearError(at: ErrorAt) {
    if (error?.at === at || error?.at === 'form') setError(null)
  }

  /** Asks the old server what it is; the contacts address it publishes fills the field unless one was typed. */
  async function runProbe(): Promise<boolean> {
    const key = probeKey(source)
    setProbe({ status: 'probing', key })
    try {
      const result = await probeImport({ ...source, host: source.host.trim() })
      setProbe({ status: 'done', key, result })
      if (!contactsTouched && result.contacts !== null) setContacts(result.contacts)
      return true
    } catch (err) {
      console.warn('Asking the source server what it is failed', err)
      if (err instanceof ApiError && err.code === 'invalid_request' && err.field?.startsWith('source.')) {
        // Something typed is wrong: said beside the fields, and asked again once fixed.
        setProbe({ status: 'idle' })
        fail('source', adminErrorText(err, 'admin.import.probeFailed'))
        return false
      }
      const unreachable = err instanceof ApiError && err.code === 'source_unreachable'
      const reason = unreachable
        ? t('admin.import.noAnswer', { address: `${source.host.trim()}:${source.port}` })
        : adminErrorText(err, 'admin.import.probeFailed')
      setProbe({ status: 'failed', key, unreachable, reason })
      return false
    }
  }

  /**
   * Each step's own check before going on; `null` when it is fine. A skipped step isn't checked, unless
   * it is being passed with Next (`passing`) and so counts again.
   */
  function problemAt(step: StepId, passing = false): { at: ErrorAt; text: string } | null {
    if (step === 'source' && !endpointComplete(source)) return { at: 'source', text: t('admin.import.sourceIncomplete') }
    if (step === 'signIn' && askKind && form === null) return { at: 'kind', text: t('admin.import.chooseKind') }
    if (step === 'signIn' && kind === 'master') {
      if (user.trim() === '') return { at: 'user', text: t('admin.import.userNeeded') }
      if (password === '') return { at: 'password', text: t('admin.import.passwordNeeded') }
    }
    if (step === 'mailboxes') {
      if (kind === 'master') {
        const elsewhere = mailboxes.filter((address) => !address.endsWith(`@${domain}`) || !LOCAL_PART.test(address.slice(0, -domain.length - 1)))
        if (elsewhere.length > 0) return { at: 'mailboxes', text: t('admin.import.notAtDomain', { domain, addresses: elsewhere.slice(0, 3).join(', ') }) }
        if (mailboxes.length === 0) return { at: 'mailboxes', text: t('admin.import.mailboxesNeeded') }
        if (mailboxes.length > MAX_MAILBOXES) return { at: 'mailboxes', text: t('admin.import.tooMany', { max: formatCount(MAX_MAILBOXES) }) }
      } else {
        const seen = new Set<string>()
        for (const row of rows) {
          const name = row.name.trim().toLowerCase()
          if (!LOCAL_PART.test(name) || name.length > 64) return { at: 'passwords', text: t('admin.invitations.invalidName') }
          const address = `${name}@${domain}`
          if (seen.has(address)) return { at: 'passwords', text: t('admin.import.listedTwice', { address }) }
          if (row.password === '') return { at: 'passwords', text: t('admin.import.rowPasswordNeeded', { address }) }
          seen.add(address)
        }
        if (rows.length > MAX_MAILBOXES) return { at: 'passwords', text: t('admin.import.tooMany', { max: formatCount(MAX_MAILBOXES) }) }
      }
    }
    if (step === 'extras' && (passing || !extrasSkipped)) {
      if (sieveOpen && sieve.host.trim() !== '' && !endpointComplete(sieve)) return { at: 'sieve', text: t('admin.import.sourceIncomplete') }
      const typed = contacts.trim()
      if (!contactsUnavailable && typed !== '' && !validContacts(typed)) return { at: 'contacts', text: t('admin.import.contactsInvalid') }
    }
    return null
  }

  async function next() {
    const problem = problemAt(stepId, true)
    if (problem !== null) {
      fail(problem.at, problem.text)
      return
    }
    setError(null)
    // The old server is asked what it is once; one that couldn't be asked holds Next back once, to be seen.
    if (stepId === 'source' && probed.status === 'idle') {
      const found = await runProbe()
      if (!found) return
    }
    setMarks((previous) => ({ ...previous, [stepId]: 'done' }))
    go(STEPS[current + 1] ?? 'review')
  }

  function skip() {
    setMarks((previous) => ({ ...previous, [stepId]: 'skipped' }))
    go(STEPS[current + 1] ?? 'review')
  }

  /** The request, or null when a step's check fails (said on that step). */
  function request(): ImportRequest | null {
    for (const step of STEPS) {
      const problem = problemAt(step)
      if (problem !== null) {
        fail(problem.at, problem.text)
        return null
      }
    }
    const base = {
      source: { ...source, host: source.host.trim(), ...(sieveGiven ? { sieve: { ...sieve, host: sieve.host.trim() } } : {}) },
      domain,
      ...(contactsGiven ? { contacts: contacts.trim() } : {}),
    }
    if (kind === 'master') {
      // A source that was told apart signs in the way the server reads from it.
      return { ...base, login: { kind: 'master', user: user.trim(), password, form: askKind && form !== null ? form : 'auto', mailboxes } }
    }
    const passwords: Record<string, string> = {}
    for (const row of rows) passwords[`${row.name.trim().toLowerCase()}@${domain}`] = row.password
    return { ...base, login: { kind: 'per_mailbox', passwords } }
  }

  function remember() {
    keep(domain, {
      source,
      sieve: sieveOpen && sieve.host.trim() !== '' ? sieve : null,
      kind,
      user,
      form,
      list,
      names: rows.map((row) => row.name),
      contacts,
    })
  }

  async function start() {
    const body = request()
    if (body === null) return
    const startedAt = Date.now()
    setError(null)
    setBusy(true)
    try {
      await startImport(body)
      remember()
      onStarted()
    } catch (err) {
      if (err instanceof ApiError && err.code === 'import_running') {
        // Someone else started one meanwhile: that one shows instead.
        notify({ tone: 'neutral', text: t('admin.import.alreadyRunning'), startedAt })
        remember()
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
  const none = <span className="text-muted-foreground">{t('admin.import.notGiven')}</span>

  const serverFact =
    probed.status === 'idle'
      ? null
      : probed.status === 'probing'
        ? t('admin.import.probing')
        : probed.status === 'failed'
          ? probed.unreachable
            ? t('admin.import.sourceUnreachable')
            : t('admin.import.serverUnknown')
          : t(SERVER_NAMES[probed.result.server])
  const chosenKind = KINDS.find((item) => item.value === form)
  // A type the person picked says so; one the server showed is just named.
  const serverOnReview = askKind && chosenKind !== undefined ? t('admin.import.chosen', { kind: t(chosenKind.label) }) : serverFact

  // Said as it happens on the first step; on the next it only stays in view.
  const found = (announce: boolean) =>
    serverFact === null ? null : probed.status === 'failed' ? (
      <Notice tone="warning" role={announce ? 'alert' : 'status'}>
        <p className="font-medium">{serverFact}</p>
        <p className="break-words">{probed.reason}</p>
      </Notice>
    ) : (
      <Facts
        items={[
          {
            label: t('admin.import.server'),
            value: (
              <span role="status" className="inline-flex items-center gap-1.5">
                {probed.status === 'probing' && <LoaderCircleIcon aria-hidden="true" className="size-3.5 motion-safe:animate-spin" />}
                {serverFact}
              </span>
            ),
          },
          ...(probed.status === 'done'
            ? [
                { label: t('admin.import.filters'), value: probed.result.sieve ? t('admin.import.filtersFound') : t('admin.import.filtersNotFound') },
                { label: t('admin.import.contacts'), value: probed.result.contacts !== null ? t('admin.import.filtersFound') : t('admin.import.filtersNotFound') },
              ]
            : []),
        ]}
      />
    )

  let body: ReactNode = null
  if (stepId === 'source') {
    body = (
      <div className="flex flex-col gap-3">
        <EndpointFields
          id={`${id}-source`}
          part="imap"
          legend={t('admin.import.source')}
          legendHidden
          value={source}
          disabled={busy}
          invalid={error?.at === 'source' && (source.host.trim() === '' ? (endpointPortValid(source) ? 'host' : true) : 'port')}
          describedBy={`${id}-source-error`}
          onChange={(value) => {
            setSource(value)
            clearError('source')
          }}
        />
        <FieldError id={`${id}-source-error`} text={error?.at === 'source' ? error.text : null} />
        {found(true)}
      </div>
    )
  } else if (stepId === 'signIn') {
    // One decision at a time: the server type first, only when it couldn't be told; then how to sign in.
    const kindChosen = !askKind || form !== null
    body = (
      <div className="flex flex-col gap-5">
        {found(false)}
        {askKind && (
          <div className="flex flex-col gap-1.5">
            <span id={`${id}-kind`} className="text-sm font-medium">
              {t('admin.import.serverKind')}
            </span>
            {/* '' stands for nothing chosen yet: no choice is checked. */}
            <Segmented<ImportForm | ''>
              id={`${id}-kind-choice`}
              labelledBy={`${id}-kind`}
              value={form ?? ''}
              options={KINDS.map((item) => ({ value: item.value, label: t(item.label) }))}
              onChange={(value) => {
                setForm(value === '' ? null : value)
                clearError('kind')
              }}
            />
            <FieldError id={`${id}-kind-error`} text={error?.at === 'kind' ? error.text : null} />
          </div>
        )}
        {kindChosen && (
          <div className="flex flex-col gap-1.5">
            <span id={`${id}-login`} className="text-sm font-medium">
              {t('admin.import.loginKind')}
            </span>
            <Segmented
              id={`${id}-login-choice`}
              labelledBy={`${id}-login`}
              stack
              value={kind}
              options={[
                { value: 'master', label: t('admin.import.kind.master') },
                { value: 'per_mailbox', label: t('admin.import.kind.perMailbox') },
              ]}
              onChange={(value) => {
                setKind(value)
                setError(null)
              }}
            />
          </div>
        )}
        {kindChosen && kind === 'master' && (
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
        )}
      </div>
    )
  } else if (stepId === 'mailboxes') {
    body =
      kind === 'master' ? (
        <div className="flex flex-col gap-1.5">
          <div className="flex items-baseline justify-between gap-3">
            <Label htmlFor={`${id}-mailboxes`}>{t('admin.import.addresses')}</Label>
            <span className="text-xs text-muted-foreground tabular-nums" aria-live="polite">
              {t('admin.import.mailboxCount', { count: mailboxes.length, shown: formatCount(mailboxes.length) })}
            </span>
          </div>
          <Textarea
            id={`${id}-mailboxes`}
            dir="ltr"
            rows={6}
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
            className="max-h-72 font-mono text-xs"
            value={list}
            aria-invalid={error?.at === 'mailboxes' || undefined}
            aria-describedby={described('mailboxes')}
            onChange={(event) => {
              setList(event.target.value)
              clearError('mailboxes')
            }}
          />
          <FieldError id={`${id}-mailboxes-error`} text={error?.at === 'mailboxes' ? error.text : null} />
        </div>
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
      )
  } else if (stepId === 'extras') {
    body = (
      <div className="flex flex-col gap-5">
        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${id}-contacts`}>{t('admin.import.contactsAddress')}</Label>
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
            aria-describedby={[contactsUnavailable ? `${id}-contacts-reason` : `${id}-contacts-hint`, described('contacts')].filter(Boolean).join(' ')}
            onChange={(event) => {
              setContacts(event.target.value)
              setContactsTouched(true)
              clearError('contacts')
            }}
          />
          {contactsUnavailable ? (
            <p id={`${id}-contacts-reason`} className="text-xs text-muted-foreground">
              {t('admin.import.contactsNotWithKind')}
            </p>
          ) : (
            <p id={`${id}-contacts-hint`} className="text-xs text-muted-foreground">
              {t('admin.import.contactsHint')}
            </p>
          )}
          <FieldError id={`${id}-contacts-error`} text={error?.at === 'contacts' ? error.text : null} />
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
              onChange={(value) => {
                setSieve(value)
                clearError('sieve')
              }}
            />
            <FieldError id={`${id}-sieve-error`} text={error?.at === 'sieve' ? error.text : null} />
          </CollapsibleContent>
        </Collapsible>
      </div>
    )
  } else {
    const skipped = <span className="text-muted-foreground">{t('admin.steps.skippedWord')}</span>
    const shown = addresses.slice(0, REVIEW_ADDRESSES)
    body = (
      <div className="flex flex-col gap-4">
        {error?.at === 'form' && (
          <Notice tone="danger" id={`${id}-form-error`} tabIndex={-1}>
            {error.text}
          </Notice>
        )}
        <Facts
          items={[
            { label: t('admin.import.source'), value: <span dir="ltr">{`${source.host.trim()}:${source.port}`}</span> },
            ...(serverFact !== null ? [{ label: t('admin.import.server'), value: serverOnReview }] : []),
            { label: t('admin.import.signIn'), value: kind === 'master' ? `${t('admin.import.kind.master')} · ${user.trim()}` : t('admin.import.kind.perMailbox') },
            {
              label: t('admin.import.mailboxes'),
              value: (
                <ul dir="ltr" className="flex flex-col gap-0.5">
                  {shown.map((address) => (
                    <li key={address} className="break-all">
                      {address}
                    </li>
                  ))}
                  {addresses.length > shown.length && (
                    <li dir="auto" className="text-muted-foreground">
                      {t('admin.import.andMore', { shown: formatCount(addresses.length - shown.length) })}
                    </li>
                  )}
                </ul>
              ),
            },
            {
              label: t('admin.import.contactsAddress'),
              value: extrasSkipped ? skipped : contactsGiven ? <span dir="ltr" className="break-all">{contacts.trim()}</span> : none,
            },
            {
              label: t('admin.import.sieveAddress'),
              value: extrasSkipped ? skipped : sieveGiven ? <span dir="ltr">{`${sieve.host.trim()}:${sieve.port}`}</span> : none,
            },
          ]}
        />
      </div>
    )
  }

  const step = { id: stepId, optional: stepId === 'extras' }
  // The way on is the form's submit button, so Enter in a field presses it; unavailable, Enter does nothing.
  const forward =
    stepId === 'review' ? (
      <UnavailableIf reason={startReason}>
        <Button type="submit" disabled={busy}>
          {busy ? t('admin.import.starting') : t('admin.import.startButton')}
        </Button>
      </UnavailableIf>
    ) : (
      <UnavailableIf reason={stepId === 'signIn' && askKind && form === null ? t('admin.import.chooseKind') : undefined}>
        <Button type="submit" disabled={busy || probed.status === 'probing'}>
          {/* The server didn't answer: the way on goes on all the same, and says so. */}
          {stepId === 'source' && probed.status === 'failed' ? t('admin.import.continueAnyway') : t('admin.providers.next')}
        </Button>
      </UnavailableIf>
    )

  // Each step opens on its first field to type in; without one, on its heading.
  const firstField: Partial<Record<StepId, string>> = {
    source: `${id}-source-host`,
    signIn: askKind ? `${id}-kind-choice` : kind === 'master' ? `${id}-user` : `${id}-login-choice`,
    mailboxes: kind === 'master' ? `${id}-mailboxes` : `${id}-row-0-name`,
    extras: contactsUnavailable ? undefined : `${id}-contacts`,
  }

  // Closing loses something once a step is passed or the address typed differs from where it started.
  const dirty = Object.keys(marks).length > 0 || stepId !== 'source' || source.host.trim() !== (before?.source.host ?? '')

  return (
    <WizardDialog open={open} title={t('admin.import.wizardTitle', { domain })} dirty={dirty} discardTitle={t('admin.import.discard')} onClose={onClose}>
      <Wizard
        label={t('admin.import.stepsLabel')}
        steps={STEPS.map((item) => ({ id: item, label: t(STEP_LABELS[item]), optional: item === 'extras', focusOnOpen: firstField[item] }))}
        current={current}
        marks={marks}
        onSelect={(index) => go(STEPS[index] ?? 'source')}
        onSubmit={() => void (stepId === 'review' ? start() : next())}
        actions={
          <WizardActions onBack={current > 0 ? () => go(STEPS[current - 1] ?? 'source') : undefined} backDisabled={busy} onSkip={step.optional ? skip : undefined} skipDisabled={busy}>
            {forward}
          </WizardActions>
        }
      >
        {body}
      </Wizard>
    </WizardDialog>
  )
}
