/**
 * Settings → System emails: where Eigenpost's own mail comes from. On the bundled server that is one of its
 * system mailboxes, picked from a list, and Eigenpost does the rest; otherwise another mail server, typed in.
 * Invitations come from the same sender or from one of their own. Each sender can be tested before saving.
 */
import { useId, useState, type FormEvent } from 'react'
import { Select as SelectPrimitive } from '@base-ui/react/select'
import { ApiError, addSystemMailbox, getSettings, listSystemMailboxes } from '@eigenpost/api'
import type { ServerEndpoint, ServerSecurity, Setting, SystemMailSetting, SystemMailTest, SystemMailUpdate } from '@eigenpost/api/types'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Notice } from '@eigenpost/ui/components/notice'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@eigenpost/ui/components/select'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { AdminLoadError, Page, PageHeader, Segmented } from '@/sections/admin-shared'
import { LeaveGuard } from '@/sections/access-rows'
import { SaveButton, SettingCard } from '@/sections/settings-card'
import { same, useSettingSave } from '@/sections/settings-save'
import { SenderCredentials, SenderTest } from '@/sections/settings-sender'
import {
  NO_INVITATION_SENDER,
  invitationsDraft,
  invitationsUpdate,
  signInModeOf,
  type InvitationsDraft,
  type SignInMode,
} from '@/sections/settings-sender-draft'
import { USUAL_PORTS, emptyEndpoint, endpointPortValid } from '@/server-endpoint'
import { adminErrorText, useAdminLoad } from '@/use-admin'
import { useOfflineReason } from '@/offline'
import { useT, type TranslationKey } from '@/i18n'
import { useDomains } from '@/domains-state'
import { validLocalPart } from '@/local-part'

/** Send from's choice for a server typed in; a mailbox's choice is its address, which always holds an `@`. */
const ANOTHER = 'another'
/** Invitations from's choice for the sender above. */
const SAME = 'same'
const NEW_MAILBOX = 'new-mailbox'
const NOT_LOADED = 'not-loaded'

/** The bundled server's system mailboxes: still loading, listed, none for want of a bundled server, or failed. */
type Mailboxes = { kind: 'loading' } | { kind: 'list'; list: string[] } | { kind: 'unsupported' } | { kind: 'failed' }

export function SystemEmailsSection() {
  const t = useT()
  const settings = useAdminLoad(getSettings)
  const mailboxLoad = useAdminLoad(listSystemMailboxes)
  const [saved, setSaved] = useState<Setting<SystemMailSetting> | null>(null)
  const setting = saved ?? settings.data?.systemMail ?? null

  const mailboxes: Mailboxes =
    mailboxLoad.data !== null
      ? { kind: 'list', list: mailboxLoad.data }
      : mailboxLoad.error instanceof ApiError && mailboxLoad.error.code === 'not_supported'
        ? { kind: 'unsupported' }
        : mailboxLoad.error !== null
          ? { kind: 'failed' }
          : { kind: 'loading' }

  return (
    <Page width="form">
      <PageHeader title={t('admin.settings.systemEmails.title')} lead={t('admin.settings.systemEmails.lead')} />
      {settings.error !== null && <AdminLoadError error={settings.error} fallback="admin.settings.loadFailed" onRetry={settings.reload} />}
      {setting === null && settings.error === null && (
        <div className="flex flex-col gap-4" role="status">
          <span className="sr-only">{t('admin.loading')}</span>
          <Skeleton className="h-64 w-full rounded-xl" />
        </div>
      )}
      {setting !== null && (
        <SystemEmailsForm key={JSON.stringify(setting.value)} stored={setting.value} mailboxes={mailboxes} onSaved={setSaved} />
      )}
    </Page>
  )
}

/** The form as typed. The fields of the mode not chosen keep what was typed until the page is left. */
interface Draft {
  /** A system mailbox's address, `NEW_MAILBOX`, or `ANOTHER`. */
  source: string
  /** A system mailbox made on save: the part before @, and its domain. */
  newName: string
  newDomain: string
  name: string
  from: string
  smtp: ServerEndpoint
  mode: SignInMode
  username: string
  password: string
  replacing: boolean
  /** From a system mailbox: `""` for the sender above, or another system mailbox. */
  invitationsMailbox: string
  /** From another mail server: invitations have an address of their own. */
  invitationsOwn: boolean
  invitations: InvitationsDraft
}

/** `Name <address>` split into its parts; a bare address has no name. */
function splitAddress(address: string): { name: string; email: string } {
  const match = /^\s*"?([^"<]*?)"?\s*<([^>]*)>\s*$/.exec(address)
  return match === null ? { name: '', email: address.trim() } : { name: match[1] ?? '', email: (match[2] ?? '').trim() }
}

function joinAddress(name: string, email: string): string {
  const shown = name.trim()
  return shown === '' ? email.trim() : `${shown} <${email.trim()}>`
}

function draftOf(stored: SystemMailSetting): Draft {
  const onMailbox = stored.mailbox !== ''
  const parsed = splitAddress(stored.address)
  return {
    source: onMailbox ? stored.mailbox : ANOTHER,
    newName: 'noreply',
    newDomain: '',
    name: stored.name !== '' ? stored.name : parsed.name,
    // A mailbox's server and key are Eigenpost's: another server starts empty rather than from them.
    from: onMailbox ? '' : parsed.email,
    smtp: !onMailbox && stored.smtp.host !== '' ? stored.smtp : emptyEndpoint('smtp'),
    mode: onMailbox ? 'password' : signInModeOf(stored.username),
    username: onMailbox ? '' : stored.username,
    password: '',
    replacing: onMailbox || !stored.passwordSet,
    invitationsMailbox: stored.invitations.mailbox,
    invitationsOwn: !onMailbox && stored.invitations.address !== '',
    invitations: invitationsDraft(onMailbox ? NO_INVITATION_SENDER : stored.invitations),
  }
}

/** The sender alone, from another mail server, as `PUT` and its test take it. */
function senderOf(draft: Draft) {
  const address = joinAddress(draft.name, draft.from)
  if (draft.mode === 'none') return { address, smtp: draft.smtp, username: '', password: '' }
  return {
    address,
    smtp: draft.smtp,
    username: draft.username.trim(),
    ...(draft.replacing && draft.password !== '' ? { password: draft.password } : {}),
  }
}

/** The address of the mailbox the sender is on: the one picked, or the one to make. */
function mailboxOf(draft: Draft): string {
  return draft.source === NEW_MAILBOX ? `${draft.newName.trim()}@${draft.newDomain}` : draft.source
}

function bodyOf(draft: Draft): SystemMailUpdate {
  if (draft.source !== ANOTHER) {
    return { mailbox: mailboxOf(draft), name: draft.name.trim(), invitations: { mailbox: draft.invitationsMailbox } }
  }
  const invitations = draft.invitationsOwn ? draft.invitations : { ...draft.invitations, from: '' }
  return { ...senderOf(draft), invitations: invitationsUpdate(invitations) }
}

const NAME_REFUSED = /[<>"]/

/** Why the sender can't be saved or tested yet, the first field that says so, or null. */
function senderHeld(draft: Draft): { key: TranslationKey; field: string } | null {
  if (NAME_REFUSED.test(draft.name)) return { key: 'admin.settings.systemEmails.nameInvalid', field: 'name' }
  if (draft.source === NEW_MAILBOX && !validLocalPart(draft.newName.trim())) return { key: 'admin.invitations.invalidName', field: 'new-name' }
  if (draft.source !== ANOTHER) return null
  if (draft.from.trim() === '') return { key: 'admin.settings.systemEmails.needFrom', field: 'from' }
  if (draft.smtp.host.trim() === '') return { key: 'admin.settings.systemEmails.needServer', field: 'host' }
  if (!endpointPortValid(draft.smtp)) return { key: 'admin.settings.systemMail.needPort', field: 'port' }
  return null
}

function invitationsHeld(draft: Draft): { key: TranslationKey; field: string } | null {
  if (draft.source === ANOTHER && draft.invitationsOwn && draft.invitations.from.trim() === '') {
    return { key: 'admin.settings.systemEmails.needInvitationsFrom', field: 'invitations-from' }
  }
  return null
}

function SystemEmailsForm({
  stored,
  mailboxes,
  onSaved,
}: {
  stored: SystemMailSetting
  mailboxes: Mailboxes
  onSaved: (setting: Setting<SystemMailSetting>) => void
}) {
  const t = useT()
  const domains = useDomains()
  const domainNames = (domains.data ?? []).map((item) => item.domain)
  const id = useId()
  const offlineReason = useOfflineReason()
  const [initial] = useState(() => draftOf(stored))
  const [draft, setDraft] = useState(initial)
  // Set by a save of an incomplete form: the fields still missing are marked from then on.
  const [showMissing, setShowMissing] = useState(false)
  const title = t('admin.settings.systemEmails.title')
  // Mailboxes made here, listed until the list is read again.
  const [made, setMade] = useState<string[]>([])
  const [making, setMaking] = useState(false)
  const [makeError, setMakeError] = useState<string | null>(null)
  const { save, busy: saving, error, field } = useSettingSave('systemMail', title, onSaved, (err) => {
    const refusal: string | undefined = err instanceof ApiError ? err.code : undefined
    return refusal === 'not_system_mailbox' ? t('admin.settings.systemEmails.notSystemMailbox') : adminErrorText(err, 'admin.settings.saveFailed')
  })
  const busy = saving || making
  const set = (part: Partial<Draft>) => setDraft((previous) => ({ ...previous, ...part }))
  const makingNew = draft.source === NEW_MAILBOX

  const another = draft.source === ANOTHER
  const body = bodyOf(draft)
  const dirty = !same(body, bodyOf(initial))
  const held = senderHeld(draft) ?? invitationsHeld(draft)
  const marked = showMissing ? held?.field : undefined
  const senderReason = senderHeld(draft)
  const senderTestReason =
    offlineReason ?? (senderReason !== null ? t(senderReason.key) : makingNew ? t('admin.settings.systemEmails.saveFirst') : undefined)
  const invitationsReason = invitationsHeld(draft)
  const invitationsTestReason = senderTestReason ?? (invitationsReason === null ? undefined : t(invitationsReason.key))
  const ownInvitations = another ? draft.invitationsOwn : draft.invitationsMailbox !== ''

  // The mailboxes to pick from: those listed, and the ones in force even when the list didn't load.
  const listed = mailboxes.kind === 'list' ? mailboxes.list : []
  const known = [...new Set([...listed, ...made, stored.mailbox, stored.invitations.mailbox].filter((address) => address !== ''))].sort()
  const sourceItems = [
    ...known.map((address) => ({ value: address, label: address })),
    { value: NEW_MAILBOX, label: t('admin.settings.systemEmails.newMailbox') },
    { value: ANOTHER, label: t('admin.settings.systemEmails.anotherServer') },
  ]
  const aboveAnother = known.length > 0 || mailboxes.kind === 'list' || mailboxes.kind === 'failed'
  const invitationChoices = known.filter((address) => address !== draft.source)
  const invitationItems = another
    ? [
        { value: SAME, label: t('admin.settings.systemEmails.sameAsAbove') },
        { value: ANOTHER, label: t('admin.settings.systemEmails.anotherAddress') },
      ]
    : [{ value: SAME, label: t('admin.settings.systemEmails.sameAsAbove') }, ...invitationChoices.map((address) => ({ value: address, label: address }))]
  const invitationsValue = another ? (draft.invitationsOwn ? ANOTHER : SAME) : draft.invitationsMailbox === '' ? SAME : draft.invitationsMailbox

  // Signing in over a connection without encryption sends the password as it is, for either sender.
  const senderSignsIn = draft.mode === 'password' && (draft.password !== '' || (stored.passwordSet && stored.mailbox === '' && !draft.replacing))
  const invitationsSignIn =
    draft.invitationsOwn &&
    draft.invitations.mode === 'password' &&
    (draft.invitations.password !== '' || (stored.invitations.passwordSet && stored.mailbox === '' && !draft.invitations.replacing))
  const plainPassword = another && draft.smtp.tls === 'none' && (senderSignsIn || invitationsSignIn)

  const senderTest: SystemMailTest =
    'mailbox' in body ? { ...body, which: 'system' } : { ...senderOf(draft), which: 'system' }
  const invitationsTest: SystemMailTest = { ...body, which: 'invitations' }

  function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!dirty) return
    if (held !== null) {
      setShowMissing(true)
      document.getElementById(`${id}-${held.field}`)?.focus()
      return
    }
    void submit()
  }

  async function submit() {
    if (!makingNew) {
      await save(body)
      return
    }
    // The new mailbox is made first; once made it is an ordinary choice, so a failed save is retried without it.
    const address = mailboxOf(draft)
    setMaking(true)
    setMakeError(null)
    try {
      await addSystemMailbox(address)
    } catch (err) {
      const code = err instanceof ApiError ? err.code : undefined
      setMakeError(code === 'not_supported' ? t('admin.system.notSupported') : adminErrorText(err, 'admin.mailboxes.addFailed'))
      return
    } finally {
      setMaking(false)
    }
    setMade((previous) => [...previous, address])
    set({ source: address })
    await save({ ...body, mailbox: address })
  }

  function chooseSource(source: string) {
    setMakeError(null)
    if (source === NEW_MAILBOX) {
      // Beside the mailbox in use, else on the first domain.
      const beside = draft.source.split('@')[1]
      const domain = draft.newDomain !== '' ? draft.newDomain : beside !== undefined && domainNames.includes(beside) ? beside : (domainNames[0] ?? '')
      set({ source, newDomain: domain })
      return
    }
    // A mailbox can't send the invitations beside itself: picking it for both is the same as one.
    set({ source, invitationsMailbox: draft.invitationsMailbox === source ? '' : draft.invitationsMailbox })
  }

  function setSecurity(security: ServerSecurity) {
    const usual = USUAL_PORTS.smtp
    const port = draft.smtp.port === usual[draft.smtp.tls] ? usual[security] : draft.smtp.port
    set({ smtp: { ...draft.smtp, tls: security, port } })
  }

  const fields: Record<string, string> = {
    mailbox: `${id}-source`,
    name: `${id}-name`,
    address: `${id}-from`,
    smtp: `${id}-host`,
    'smtp.host': `${id}-host`,
    'smtp.port': `${id}-port`,
    username: `${id}-username`,
    password: `${id}-password`,
    invitations: `${id}-invitations-source`,
    'invitations.mailbox': `${id}-invitations-source`,
    'invitations.address': `${id}-invitations-from`,
    'invitations.username': `${id}-invitations-username`,
    'invitations.password': `${id}-invitations-password`,
  }
  const securityChoices: Array<{ value: ServerSecurity; label: string }> = [
    { value: 'tls', label: t('admin.server.tls') },
    { value: 'starttls', label: t('admin.server.starttls') },
    { value: 'none', label: t('admin.settings.systemEmails.noEncryption') },
  ]
  const missingText = held === null ? null : t(held.key)
  const markedProps = (name: string) =>
    marked === name ? { 'aria-invalid': true as const, 'aria-describedby': `${id}-missing` } : {}
  // What is missing, said under the field it is about.
  const missingFor = (...names: string[]) =>
    marked !== undefined && names.includes(marked) && missingText !== null ? (
      <p id={`${id}-missing`} className="text-sm text-destructive">
        {missingText}
      </p>
    ) : null

  return (
    <form noValidate onSubmit={handleSubmit}>
      <LeaveGuard dirty={dirty && !busy} />
      <SettingCard
        id={id}
        title={title}
        bare
        error={error}
        errorField={field}
        fieldId={(name) => fields[name]}
        footer={<SaveButton busy={busy} dirty={dirty} reason={missingText ?? undefined} />}
      >
        {stored.address === '' && stored.mailbox === '' && (
          <Notice tone="warning" role="status">
            {t('admin.settings.systemMail.effect')}
          </Notice>
        )}
        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${id}-source`}>{t('admin.settings.systemEmails.sendFrom')}</Label>
          <Select value={draft.source} items={sourceItems} disabled={busy} onValueChange={(next) => {
              if (typeof next === 'string') chooseSource(next)
            }}
          >
            <SelectTrigger id={`${id}-source`} className="w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {known.map((address) => (
                <SelectItem key={address} value={address}>
                  <span dir="ltr">{address}</span>
                </SelectItem>
              ))}
              {mailboxes.kind === 'list' && (
                <SelectItem value={NEW_MAILBOX} disabled={domainNames.length === 0}>
                  {t('admin.settings.systemEmails.newMailbox')}
                </SelectItem>
              )}
              {mailboxes.kind === 'failed' && (
                <SelectItem value={NOT_LOADED} disabled>
                  {t('admin.settings.systemEmails.mailboxesFailed')}
                </SelectItem>
              )}
              {aboveAnother && <SelectPrimitive.Separator className="pointer-events-none -mx-1 my-1 h-px bg-border" />}
              <SelectItem value={ANOTHER}>{t('admin.settings.systemEmails.anotherServer')}</SelectItem>
            </SelectContent>
          </Select>
        </div>

        {makingNew && (
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${id}-new-name`}>{t('admin.address')}</Label>
            <div dir="ltr" className="flex items-center gap-1.5">
              <Input
                id={`${id}-new-name`}
                autoComplete="off"
                maxLength={64}
                className="min-w-0 flex-1"
                value={draft.newName}
                disabled={busy}
                {...markedProps('new-name')}
                aria-invalid={marked === 'new-name' || makeError !== null ? true : undefined}
                onChange={(event) => {
                  setMakeError(null)
                  set({ newName: event.target.value })
                }}
              />
              {domainNames.length > 1 ? (
                <Select value={draft.newDomain} items={domainNames.map((name) => ({ value: name, label: `@${name}` }))} disabled={busy} onValueChange={(next) => {
                    if (typeof next === 'string') set({ newDomain: next })
                  }}
                >
                  <SelectTrigger aria-label={t('admin.section.domains')} className="w-auto shrink-0">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {domainNames.map((name) => (
                      <SelectItem key={name} value={name}>
                        @{name}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              ) : (
                <span className="shrink-0 text-sm text-muted-foreground">@{draft.newDomain}</span>
              )}
            </div>
            {missingFor('new-name')}
            {makeError !== null && <p className="text-sm text-destructive">{makeError}</p>}
          </div>
        )}

        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${id}-name`}>{t('admin.settings.systemEmails.name')}</Label>
          <Input
            id={`${id}-name`}
            autoComplete="off"
            maxLength={64}
            placeholder="Example Mail"
            value={draft.name}
            disabled={busy}
            {...markedProps('name')}
            onChange={(event) => set({ name: event.target.value })}
          />
          {missingFor('name')}
        </div>

        {another && (
          <>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor={`${id}-from`}>{t('admin.settings.systemEmails.fromAddress')}</Label>
              <Input
                id={`${id}-from`}
                type="email"
                dir="ltr"
                autoComplete="off"
                spellCheck={false}
                placeholder="no-reply@example.com"
                value={draft.from}
                disabled={busy}
                {...markedProps('from')}
                onChange={(event) => set({ from: event.target.value })}
              />
              {missingFor('from')}
            </div>
            <div className="grid grid-cols-2 gap-4 sm:grid-cols-[minmax(0,1fr)_6rem_9rem]">
              <div className="col-span-2 flex min-w-0 flex-col gap-1.5 sm:col-span-1">
                <Label htmlFor={`${id}-host`}>{t('admin.settings.systemEmails.server')}</Label>
                <Input
                  id={`${id}-host`}
                  dir="ltr"
                  autoComplete="off"
                  autoCapitalize="none"
                  spellCheck={false}
                  placeholder="smtp.example.com"
                  value={draft.smtp.host}
                  disabled={busy}
                  {...markedProps('host')}
                  onChange={(event) => set({ smtp: { ...draft.smtp, host: event.target.value.trim() } })}
                />
              </div>
              <div className="flex min-w-0 flex-col gap-1.5">
                <Label htmlFor={`${id}-port`}>{t('auth.credentials.port')}</Label>
                <Input
                  id={`${id}-port`}
                  dir="ltr"
                  // Text, not a number field: a scroll wheel or an arrow key must never change a port.
                  inputMode="numeric"
                  pattern="[0-9]*"
                  maxLength={5}
                  autoComplete="off"
                  className="tabular-nums"
                  value={Number.isNaN(draft.smtp.port) ? '' : String(draft.smtp.port)}
                  disabled={busy}
                  {...markedProps('port')}
                  onChange={(event) => {
                    const digits = event.target.value.replace(/\D/g, '')
                    set({ smtp: { ...draft.smtp, port: digits === '' ? Number.NaN : Number(digits) } })
                  }}
                />
              </div>
              <div className="flex min-w-0 flex-col gap-1.5">
                <Label htmlFor={`${id}-encryption`}>{t('admin.settings.systemEmails.encryption')}</Label>
                <Select
                  value={draft.smtp.tls}
                  items={securityChoices}
                  disabled={busy}
                  onValueChange={(next) => {
                    if (next === 'tls' || next === 'starttls' || next === 'none') setSecurity(next)
                  }}
                >
                  <SelectTrigger id={`${id}-encryption`} className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {securityChoices.map((choice) => (
                      <SelectItem key={choice.value} value={choice.value}>
                        {choice.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
            </div>
            {missingFor('host', 'port')}
            <SignInFields
              id={id}
              mode={draft.mode}
              onMode={(mode) => set({ mode })}
              username={draft.username}
              onUsername={(username) => set({ username })}
              password={draft.password}
              onPassword={(password) => set({ password })}
              passwordSet={stored.mailbox === '' && stored.passwordSet}
              replacing={draft.replacing}
              onReplacing={(replacing) => set({ replacing })}
              disabled={busy}
            />
            {plainPassword && (
              <Notice tone="warning" role="status">
                {t('admin.settings.systemEmails.plainPassword')}
              </Notice>
            )}
          </>
        )}

        <SenderTest body={senderTest} reason={senderTestReason} />

        <div role="group" aria-labelledby={`${id}-invitations-label`} className="flex min-w-0 flex-col gap-4 border-t pt-6">
          <div className="flex flex-col gap-1.5">
            <Label id={`${id}-invitations-label`} htmlFor={`${id}-invitations-source`}>
              {t('admin.settings.systemEmails.invitationsFrom')}
            </Label>
            <Select
              value={invitationsValue}
              items={invitationItems}
              disabled={busy}
              onValueChange={(next) => {
                if (typeof next !== 'string') return
                if (another) set({ invitationsOwn: next === ANOTHER })
                else set({ invitationsMailbox: next === SAME ? '' : next })
              }}
            >
              <SelectTrigger id={`${id}-invitations-source`} className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {invitationItems.map((item) => (
                  <SelectItem key={item.value} value={item.value}>
                    {item.value === SAME || item.value === ANOTHER ? item.label : <span dir="ltr">{item.label}</span>}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          {another && draft.invitationsOwn && (
            <>
              <div className="flex flex-col gap-1.5">
                <Label htmlFor={`${id}-invitations-from`}>{t('admin.settings.systemEmails.fromAddress')}</Label>
                <Input
                  id={`${id}-invitations-from`}
                  dir="ltr"
                  autoComplete="off"
                  spellCheck={false}
                  placeholder="invites@example.com"
                  value={draft.invitations.from}
                  disabled={busy}
                  {...markedProps('invitations-from')}
                  onChange={(event) => set({ invitations: { ...draft.invitations, from: event.target.value } })}
                />
                {missingFor('invitations-from')}
              </div>
              <SignInFields
                id={`${id}-invitations`}
                mode={draft.invitations.mode}
                onMode={(mode) => set({ invitations: { ...draft.invitations, mode } })}
                username={draft.invitations.username}
                onUsername={(username) => set({ invitations: { ...draft.invitations, username } })}
                password={draft.invitations.password}
                onPassword={(password) => set({ invitations: { ...draft.invitations, password } })}
                passwordSet={stored.mailbox === '' && stored.invitations.passwordSet}
                replacing={draft.invitations.replacing}
                onReplacing={(replacing) => set({ invitations: { ...draft.invitations, replacing } })}
                disabled={busy}
              />
            </>
          )}
          {ownInvitations && <SenderTest body={invitationsTest} reason={invitationsTestReason} />}
        </div>
      </SettingCard>
    </form>
  )
}

/** With a password or without signing in, and the user name and password when with one. */
function SignInFields({
  id,
  mode,
  onMode,
  ...credentials
}: {
  /** The prefix of the fields' ids: `-signin`, `-username` and `-password` follow it. */
  id: string
  mode: SignInMode
  onMode: (mode: SignInMode) => void
  username: string
  onUsername: (value: string) => void
  password: string
  onPassword: (value: string) => void
  passwordSet: boolean
  replacing: boolean
  onReplacing: (replacing: boolean) => void
  disabled: boolean
}) {
  const t = useT()
  return (
    <>
      <div className="flex flex-col gap-1.5">
        <span id={`${id}-signin`} className="text-sm font-medium">
          {t('admin.settings.systemMail.signIn')}
        </span>
        <Segmented
          labelledBy={`${id}-signin`}
          value={mode}
          disabled={credentials.disabled}
          options={[
            { value: 'password', label: t('admin.settings.systemEmails.withPassword') },
            { value: 'none', label: t('admin.settings.systemEmails.withoutSignIn') },
          ]}
          onChange={onMode}
        />
      </div>
      {mode === 'password' && <SenderCredentials id={id} {...credentials} />}
    </>
  )
}

