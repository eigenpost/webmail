/**
 * Where a domain's DMARC and TLS reports go, on its Checks page: per kind, the address on the domain that
 * receives them and the mailbox that holds them. Both empty turns that kind off.
 */
import { useCallback, useEffect, useId, useState } from 'react'
import { useLocation } from 'react-router'
import { ApiError, getReportAddresses, listMailboxes, setReportAddresses } from '@eigenpost/api'
import type { ReportAddress, ReportAddresses, ReportKind } from '@eigenpost/api/types'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { AdminLoadError, SearchableSelect } from '@/sections/admin-shared'
import { SaveButton, SettingCard } from '@/sections/settings-card'
import { LeaveGuard } from '@/sections/access-rows'
import { same } from '@/sections/settings-save'
import { mailChangeErrorText, useAdminLoad } from '@/use-admin'
import { useT } from '@/i18n'

const KINDS: readonly ReportKind[] = ['dmarc', 'tls']

/** Where the form is on its page, for a link from elsewhere (`#report-addresses`). */
export const REPORT_ADDRESSES_ANCHOR = 'report-addresses'

/** The fields a refused save can name, as the server names them. */
const FIELDS: readonly string[] = KINDS.flatMap((kind) => [`${kind}.address`, `${kind}.mailbox`])

function inputId(formId: string, field: string): string {
  return `${formId}-${field.replace('.', '-')}`
}

// Not an address (no local part), so it can't clash with a mailbox.
const NO_MAILBOX = '@'

/** The part before `@domain`; an address elsewhere (not expected) stays whole so nothing is lost. */
function localPart(address: string, domain: string): string {
  const suffix = `@${domain}`
  return address.toLowerCase().endsWith(suffix) ? address.slice(0, -suffix.length) : address
}

/** What the fields hold: the local part of the address and the mailbox, `''` for none. */
type Draft = Record<ReportKind, { local: string; mailbox: string }>

function toDraft(stored: ReportAddresses, domain: string): Draft {
  return {
    dmarc: { local: localPart(stored.dmarc.address, domain), mailbox: stored.dmarc.mailbox },
    tls: { local: localPart(stored.tls.address, domain), mailbox: stored.tls.mailbox },
  }
}

function toAddresses(draft: Draft, domain: string): ReportAddresses {
  const one = (kind: ReportKind): ReportAddress => {
    const local = draft[kind].local.trim()
    return { address: local === '' ? '' : local.includes('@') ? local : `${local}@${domain}`, mailbox: draft[kind].mailbox }
  }
  return { dmarc: one('dmarc'), tls: one('tls') }
}

export function ReportAddressesCard({ domain }: { domain: string }) {
  const t = useT()
  const load = useCallback(() => getReportAddresses(domain), [domain])
  const { data, error, reload } = useAdminLoad(load)
  const loadMailboxes = useCallback(() => listMailboxes(domain), [domain])
  const mailboxes = useAdminLoad(loadMailboxes)

  if (error !== null) {
    return (
      <section className="flex flex-col gap-3" aria-label={t('admin.reportAddresses.title')}>
        <h2 className="text-base font-semibold">{t('admin.reportAddresses.title')}</h2>
        <AdminLoadError error={error} fallback="admin.reportAddresses.loadFailed" onRetry={reload} />
      </section>
    )
  }
  if (data === null) {
    return (
      <div className="flex max-w-3xl flex-col gap-3" role="status">
        <span className="sr-only">{t('admin.loading')}</span>
        <Skeleton className="h-5 w-40" />
        <Skeleton className="h-24 w-full" />
      </div>
    )
  }
  return <ReportAddressesForm key={JSON.stringify(data)} domain={domain} stored={data} mailboxes={(mailboxes.data ?? []).map((item) => item.address)} mailboxesLoaded={mailboxes.data !== null} onSaved={reload} />
}

function ReportAddressesForm({
  domain,
  stored,
  mailboxes,
  mailboxesLoaded,
  onSaved,
}: {
  domain: string
  stored: ReportAddresses
  mailboxes: readonly string[]
  mailboxesLoaded: boolean
  onSaved: () => void
}) {
  const t = useT()
  const id = useId()
  const notify = useNotify()
  const [draft, setDraft] = useState<Draft>(() => toDraft(stored, domain))
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [field, setField] = useState<string | null>(null)
  const next = toAddresses(draft, domain)
  const dirty = !same(next, stored)
  // An address with nowhere to keep its reports, or a mailbox with no address to receive them, can't be saved.
  const half = KINDS.some((kind) => (next[kind].address === '') !== (next[kind].mailbox === ''))
  const fieldId = (name: string) => inputId(id, name)
  // A refusal naming a field shows under it; anything else at the top of the form.
  const fieldError = error !== null && field !== null && FIELDS.includes(field) ? field : null
  const { hash } = useLocation()

  // Arrived by a link to the form: it comes into view with its first field ready.
  useEffect(() => {
    if (hash !== `#${REPORT_ADDRESSES_ANCHOR}`) return
    const first = document.getElementById(inputId(id, 'dmarc.address'))
    first?.scrollIntoView({ block: 'center' })
    first?.focus({ preventScroll: true })
  }, [hash, id])

  // Once per refusal of a field, after the fields are enabled again.
  useEffect(() => {
    if (fieldError !== null && !busy) document.getElementById(inputId(id, fieldError))?.focus()
  }, [fieldError, busy, id])

  const errorUnder = (name: string) =>
    fieldError === name ? (
      <p id={`${fieldId(name)}-error`} className="text-sm text-destructive">
        {error}
      </p>
    ) : null

  async function save() {
    const startedAt = Date.now()
    setBusy(true)
    setError(null)
    try {
      await setReportAddresses(domain, next)
      notify({ tone: 'success', text: t('admin.settings.saved', { setting: t('admin.reportAddresses.title') }), startedAt })
      onSaved()
    } catch (err) {
      setField(err instanceof ApiError ? (err.field ?? null) : null)
      setError(mailChangeErrorText(err, 'admin.reportAddresses.saveFailed'))
    } finally {
      setBusy(false)
    }
  }

  function change(kind: ReportKind, part: Partial<Draft[ReportKind]>) {
    if (fieldError !== null) setError(null)
    setDraft((current) => ({ ...current, [kind]: { ...current[kind], ...part } }))
  }

  return (
    <form
      noValidate
      className="max-w-3xl"
      onSubmit={(event) => {
        event.preventDefault()
        if (dirty && !half) void save()
      }}
    >
      <LeaveGuard dirty={dirty && !busy} />
      <SettingCard
        id={`${id}-card`}
        anchor={REPORT_ADDRESSES_ANCHOR}
        title={t('admin.reportAddresses.title')}
        description={t('admin.reportAddresses.description')}
        error={fieldError === null ? error : null}
        footer={<SaveButton busy={busy} dirty={dirty} reason={half ? t('admin.reportAddresses.both') : undefined} />}
      >
        {KINDS.map((kind) => {
          const mailbox = draft[kind].mailbox
          // A mailbox kept from before, on another domain, still shows as chosen.
          const choices = [...mailboxes]
          if (mailbox !== '' && !choices.includes(mailbox)) choices.unshift(mailbox)
          return (
            <fieldset key={kind} className="flex flex-col gap-3" disabled={busy}>
              <legend className="mb-3 text-sm font-semibold">{t(kind === 'dmarc' ? 'admin.reportAddresses.dmarc' : 'admin.reportAddresses.tls')}</legend>
              <div className="grid gap-3 @2xl:grid-cols-2">
                <div className="flex min-w-0 flex-col gap-1.5">
                  <Label htmlFor={fieldId(`${kind}.address`)}>{t('admin.address')}</Label>
                  <div className="flex flex-wrap items-center gap-x-1.5 gap-y-1">
                    <Input
                      id={fieldId(`${kind}.address`)}
                      autoComplete="off"
                      spellCheck={false}
                      className="min-w-32 flex-1"
                      value={draft[kind].local}
                      aria-invalid={fieldError === `${kind}.address`}
                      aria-describedby={fieldError === `${kind}.address` ? `${fieldId(`${kind}.address`)}-error` : undefined}
                      onChange={(event) => change(kind, { local: event.target.value })}
                    />
                    <span className="text-sm break-all text-muted-foreground">@{domain}</span>
                  </div>
                  {errorUnder(`${kind}.address`)}
                </div>
                <div className="flex min-w-0 flex-col gap-1.5">
                  <Label htmlFor={fieldId(`${kind}.mailbox`)}>{t('admin.reportAddresses.mailbox')}</Label>
                  <SearchableSelect
                    id={fieldId(`${kind}.mailbox`)}
                    choices={[
                      { value: NO_MAILBOX, label: t('admin.domains.catchAllNone') },
                      ...choices.map((address) => ({ value: address, label: address })),
                    ]}
                    value={mailbox === '' ? NO_MAILBOX : mailbox}
                    disabled={busy || !mailboxesLoaded}
                    searchLabel={t('admin.mailboxes.search')}
                    noMatch={t('admin.noMatch')}
                    onChange={(value) => change(kind, { mailbox: value === NO_MAILBOX ? '' : value })}
                    errorId={fieldError === `${kind}.mailbox` ? `${fieldId(`${kind}.mailbox`)}-error` : undefined}
                  />
                  {errorUnder(`${kind}.mailbox`)}
                </div>
              </div>
            </fieldset>
          )
        })}
      </SettingCard>
    </form>
  )
}
