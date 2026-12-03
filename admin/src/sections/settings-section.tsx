/**
 * The admin app's Settings pages, one per group (Assistants, Mail, Admin app), one card per setting. Each
 * card's fields start from the value in force, and a save applies at once. Passwords are only ever
 * replaced, never shown. Keys has a page of its own (`keys-section.tsx`), and the sign-in and add-account
 * lists are on Access. Enter saves a card only once something changed.
 */
import { useCallback, useEffect, useId, useState, type FormEvent, type ReactNode } from 'react'
import { useLocation } from 'react-router'
import { ApiError, getSettings, testSystemMail } from '@imapio/api'
import type {
  AssistantsSetting,
  OperatorSettingKey,
  OperatorSettings,
  ServerEndpoint,
  Setting,
  SystemMailSetting,
  SystemMailUpdate,
} from '@imapio/api/types'
import { Button } from '@imapio/ui/components/button'
import { Input } from '@imapio/ui/components/input'
import { Label } from '@imapio/ui/components/label'
import { Notice } from '@imapio/ui/components/notice'
import { Skeleton } from '@imapio/ui/components/skeleton'
import { UnavailableIf } from '@imapio/ui/components/unavailable'
import { AdminLoadError, Page, PageHeader } from '@/sections/admin-shared'
import { MailServersCard } from '@/sections/settings-mail-servers'
import { SaveBar, SaveButton, SettingCard } from '@/sections/settings-card'
import { same, useSettingSave } from '@/sections/settings-save'
import { EndpointFields } from '@/server-fields'
import { emptyEndpoint, endpointComplete, endpointPortValid } from '@/server-endpoint'
import { useAdministratorAddress } from '@/setup/setup-address'
import { adminErrorText } from '@/use-admin'
import { AnswerGroup, EntryField, EntryList, LeaveGuard, ListOption } from '@/sections/access-rows'
import { matchEntry } from '@/access-entries'
import { entryChoices } from '@/access-rules'
import { AdminHostReach, AdminHostRecords, AdminHostsField, LeaveOutDialog } from '@/admin-hosts'
import { hostOf, hostsErrorText, leftOutHost, type HostRules } from '@/admin-host-rules'
import { Segmented } from '@/sections/admin-shared'
import { useAppInfo } from '@/app-info-state'
import { useAdminLoad } from '@/use-admin'
import { useOfflineReason } from '@/offline'
import { useT, type TranslationKey } from '@/i18n'

type SettingsGroup = 'assistants' | 'mail' | 'adminApp'

const TITLES: Record<SettingsGroup, TranslationKey> = {
  assistants: 'admin.settings.assistants.title',
  mail: 'admin.settings.group.mail',
  adminApp: 'admin.settings.group.adminApp',
}

/** The Mail page's forms, which its one Save sends. */
const MAIL_FORMS = { webmail: 'mail-webmail', systemMail: 'mail-system' } as const

const LEADS = {
  assistants: 'admin.settings.assistants.lead',
  mail: 'admin.settings.mail.lead',
  adminApp: 'admin.settings.adminHosts.description',
} as const satisfies Record<SettingsGroup, TranslationKey>

export function AssistantsSettingsSection() {
  return <SettingsPage group="assistants" />
}

export function MailSettingsSection() {
  return <SettingsPage group="mail" />
}

export function AdminAppSettingsSection() {
  return <SettingsPage group="adminApp" />
}

function SettingsPage({ group }: { group: SettingsGroup }) {
  const t = useT()
  const { data, error, reload } = useAdminLoad(getSettings)
  // Each card's saves land here, so one card saving never resets what another has unsaved.
  const [saved, setSaved] = useState<Partial<OperatorSettings>>({})
  const settings = data === null ? null : { ...data, ...saved }
  const loaded = data !== null
  const { hash } = useLocation()

  // A link to one card (`#webmail`) opens the page with that card's field ready to type in.
  useEffect(() => {
    if (!loaded || hash === '') return
    document.getElementById(hash.slice(1))?.querySelector<HTMLElement>('input')?.focus()
  }, [loaded, hash])

  // Mail's sections save together: one Save sends each form with changes, and each checks and answers for itself.
  const [mailStates, setMailStates] = useState<Record<keyof typeof MAIL_FORMS, SectionState>>({
    webmail: { dirty: false, busy: false },
    systemMail: { dirty: false, busy: false },
  })
  const reportWebmail = useCallback((state: SectionState) => setMailStates((previous) => ({ ...previous, webmail: state })), [])
  const reportSystemMail = useCallback((state: SectionState) => setMailStates((previous) => ({ ...previous, systemMail: state })), [])
  const mailDirty = Object.values(mailStates).some((state) => state.dirty)
  const mailBusy = Object.values(mailStates).some((state) => state.busy)
  const mailReason = Object.values(mailStates).find((state) => state.dirty && state.reason !== undefined)?.reason
  function saveMail() {
    for (const [key, state] of Object.entries(mailStates) as Array<[keyof typeof MAIL_FORMS, SectionState]>) {
      if (state.dirty) document.querySelector<HTMLFormElement>(`#${MAIL_FORMS[key]}`)?.requestSubmit()
    }
  }

  function update<K extends OperatorSettingKey>(key: K, setting: OperatorSettings[K]) {
    setSaved((previous) => ({ ...previous, [key]: setting }))
  }

  let cards: ReactNode = null
  if (settings !== null && group === 'assistants') {
    cards = (
      <AssistantsCard
        key={`assistants-${JSON.stringify(settings.assistants)}`}
        setting={settings.assistants}
        onSaved={(next) => update('assistants', next)}
      />
    )
  } else if (settings !== null && group === 'mail') {
    cards = (
      <>
        <WebmailCard
          key={`webmail-${JSON.stringify(settings.webmail)}`}
          setting={settings.webmail}
          onSaved={(next) => update('webmail', next)}
          onState={reportWebmail}
        />
        <SystemMailCard
          key={`systemMail-${JSON.stringify(settings.systemMail)}`}
          setting={settings.systemMail}
          onSaved={(next) => update('systemMail', next)}
          onState={reportSystemMail}
        />
        <MailServersCard setting={settings.mailServers} onSaved={(next) => update('mailServers', next)} />
      </>
    )
  } else if (settings !== null) {
    cards = (
      <AdminHostsCard
        key={`adminHosts-${JSON.stringify(settings.adminHosts)}`}
        setting={settings.adminHosts}
        webmailUrl={settings.webmail.value.url}
        onSaved={(next) => update('adminHosts', next)}
      />
    )
  }

  return (
    <Page width="form">
      <PageHeader title={t(TITLES[group])} lead={t(LEADS[group])} />

      {error !== null && <AdminLoadError error={error} fallback="admin.settings.loadFailed" onRetry={reload} />}

      {settings === null && error === null && (
        <div className="flex flex-col gap-4" role="status">
          <span className="sr-only">{t('admin.loading')}</span>
          {Array.from({ length: 2 }).map((_, i) => (
            <Skeleton key={i} className="h-40 w-full rounded-xl" />
          ))}
        </div>
      )}


      {cards !== null && <div className="flex flex-col gap-10">{cards}</div>}
      {group === 'mail' && settings !== null && (
        <>
          <LeaveGuard dirty={mailDirty && !mailBusy} />
          <SaveBar>
            <SaveButton busy={mailBusy} dirty={mailDirty} reason={mailReason} onSave={saveMail} />
          </SaveBar>
        </>
      )}
    </Page>
  )
}

type AssistantsAnswer = 'anyone' | 'listed' | 'off'

/**
 * Who can connect an assistant, asked as Access asks who can sign in: anyone who can sign in, an allowlist, or no one,
 * with a blocklist to tick while assistants are on. Turning them off refuses connected assistants but keeps them.
 */
function AssistantsCard({
  setting,
  onSaved,
}: {
  setting: Setting<AssistantsSetting>
  onSaved: (setting: Setting<AssistantsSetting>) => void
}) {
  const t = useT()
  const id = useId()
  const [value, setValue] = useState<AssistantsSetting>(setting.value)
  // The Allowlist stays chosen while its list is being filled, though an empty list saves as anyone.
  const [only, setOnly] = useState(setting.value.allow.length > 0)
  // The allowlist as it was before Anyone, so choosing Allowlist again brings it back.
  const [kept, setKept] = useState<string[]>([])
  const [drafts, setDrafts] = useState({ allow: '', block: '' })
  const title = t('admin.settings.assistants.title')
  const { save, busy, error, field } = useSettingSave('assistants', title, onSaved)
  const dirty = !same(value, setting.value)
  // Turning off refuses the assistants already connected; their connections stay.
  const turningOff = setting.value.enabled && !value.enabled
  const answer: AssistantsAnswer = !value.enabled ? 'off' : only ? 'listed' : 'anyone'
  let reason: string | undefined
  if (drafts.allow.trim() !== '' || drafts.block.trim() !== '') reason = t('admin.access.entryPending')
  else if (answer === 'listed' && value.allow.length === 0) reason = t('admin.settings.access.addOne')

  function choose(next: AssistantsAnswer) {
    if (next === 'off') {
      setValue((previous) => ({ ...previous, enabled: false }))
      return
    }
    if (next === 'anyone') {
      if (value.allow.length > 0) setKept(value.allow)
      setOnly(false)
      setValue((previous) => ({ ...previous, enabled: true, allow: [] }))
      return
    }
    setOnly(true)
    setValue((previous) => ({ ...previous, enabled: true, allow: previous.allow.length === 0 ? kept : previous.allow }))
  }

  /** One of the two lists: addresses and domains, each picked from what's typed. */
  const list = (on: 'allow' | 'block', listTitle: string) => {
    const listed = value[on]
    const draft = drafts[on]
    const match = draft.trim().toLowerCase()
    return (
      <EntryList
        title={listTitle}
        level="h4"
        entries={listed.map((entry) => matchEntry(entry, t))}
        empty={t('admin.access.list.empty')}
        disabled={busy}
        onRemove={(entry) => setValue((previous) => ({ ...previous, [on]: previous[on].filter((item) => item !== entry) }))}
        field={
          <EntryField
            label={t('admin.settings.assistants.addTo', { list: listTitle })}
            placeholder={t('admin.settings.assistants.placeholder')}
            value={draft}
            // Assistants are let in by address or domain; a mail service isn't one of these.
            choices={entryChoices(draft, listed)
              .filter((entry) => !entry.startsWith('service:'))
              .map((entry) => matchEntry(entry, t))}
            none={t(listed.includes(match) ? 'admin.access.duplicate' : 'admin.patterns.invalid')}
            disabled={busy}
            onChange={(next) => setDrafts((previous) => ({ ...previous, [on]: next }))}
            onPick={(entry) => setValue((previous) => ({ ...previous, [on]: [...previous[on], entry] }))}
          />
        }
      />
    )
  }

  const blocklist = t('admin.section.blocklist')
  return (
    <form
      noValidate
      onSubmit={(event) => {
        event.preventDefault()
        if (dirty && reason === undefined) void save(value)
      }}
    >
      <LeaveGuard dirty={dirty && !busy} />
      <SettingCard
        id={id}
        title={title}
        error={error}
        errorField={field}
        bare
        footer={
          <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
            <SaveButton busy={busy} dirty={dirty} reason={reason} />
            {turningOff && <p className="text-sm text-muted-foreground">{t('admin.settings.assistants.refused')}</p>}
          </div>
        }
      >
        <AnswerGroup<AssistantsAnswer>
          question={t('admin.settings.assistants.question')}
          value={answer}
          disabled={busy}
          options={[
            { value: 'anyone', label: t('admin.settings.assistants.anyone') },
            { value: 'listed', label: t('admin.access.answer.listed'), detail: t('admin.settings.assistants.listedDetail'), content: list('allow', t('admin.access.answer.listed')) },
            { value: 'off', label: t('admin.settings.assistants.noOne'), detail: t('admin.settings.assistants.noOneDetail') },
          ]}
          onChoose={choose}
        >
          {value.enabled && (
            <ListOption
              name={blocklist}
              detail={t('admin.settings.assistants.blocklistDetail')}
              count={value.block.length}
              disabled={busy}
              onClear={() => {
                const taken = value.block
                setValue((previous) => ({ ...previous, block: [] }))
                setDrafts((previous) => ({ ...previous, block: '' }))
                return taken
              }}
              onRestore={(taken) => setValue((previous) => ({ ...previous, block: [...taken] }))}
            >
              {list('block', blocklist)}
            </ListOption>
          )}
        </AnswerGroup>
      </SettingCard>
    </form>
  )
}

/** An absolute `https` address, or `http` on this machine for development. */
function webmailUrlProblem(url: string): boolean {
  if (url === '') return false
  try {
    const parsed = new URL(url)
    if (parsed.protocol === 'https:') return false
    return !(parsed.protocol === 'http:' && (parsed.hostname === 'localhost' || parsed.hostname.endsWith('.localhost')))
  } catch {
    return true
  }
}

/** What a Mail section tells the page's one Save: whether it has changes, is saving, or why it can't yet. */
interface SectionState {
  dirty: boolean
  busy: boolean
  reason?: string
}

function WebmailCard({
  setting,
  onSaved,
  onState,
}: {
  setting: Setting<{ url: string }>
  onSaved: (setting: Setting<{ url: string }>) => void
  onState: (state: SectionState) => void
}) {
  const t = useT()
  const id = useId()
  const stored = setting.value.url ?? ''
  const [url, setUrl] = useState(stored)
  const [invalid, setInvalid] = useState(false)
  const title = t('admin.settings.webmail.title')
  const { save, busy, error, field } = useSettingSave('webmail', title, onSaved)
  const dirty = url.trim() !== stored
  useEffect(() => onState({ dirty, busy }), [dirty, busy, onState])

  function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!dirty) return
    const trimmed = url.trim()
    if (webmailUrlProblem(trimmed)) {
      setInvalid(true)
      document.getElementById(`${id}-url`)?.focus()
      return
    }
    void save({ url: trimmed })
  }

  return (
    <form id={MAIL_FORMS.webmail} noValidate onSubmit={handleSubmit}>
      <SettingCard
        id={id}
        anchor="webmail"
        title={title}
        description={t('admin.settings.webmail.description')}
        unset={stored === ''}
        effect={t('admin.settings.webmail.effect')}
        warnUnset
        error={error}
        errorField={field}
        fieldId={() => `${id}-url`}
      >
        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${id}-url`}>{t('admin.settings.webmail.url')}</Label>
          <Input
            id={`${id}-url`}
            type="url"
            dir="ltr"
            autoComplete="off"
            spellCheck={false}
            placeholder="https://mail.example.com"
            value={url}
            disabled={busy}
            aria-invalid={invalid}
            aria-describedby={invalid ? `${id}-url-error` : undefined}
            onChange={(event) => {
              setUrl(event.target.value)
              setInvalid(false)
            }}
          />
          {invalid && (
            <p id={`${id}-url-error`} role="alert" className="text-sm text-destructive">
              {t('admin.settings.webmail.invalid')}
            </p>
          )}
        </div>
      </SettingCard>
    </form>
  )
}

type SignInMode = 'password' | 'none'

/** What a test of the sender answered, for the form values it was sent with. */
type SenderTest = { sent: string; ok: true } | { sent: string; ok: false; text: string }

const STAGE_TEXT = {
  connect: 'admin.settings.systemMail.stage.connect',
  tls: 'admin.settings.systemMail.stage.tls',
  auth: 'admin.settings.systemMail.stage.auth',
  send: 'admin.settings.systemMail.stage.send',
} as const satisfies Record<string, TranslationKey>

function SystemMailCard({
  setting,
  onSaved,
  onState,
}: {
  setting: Setting<SystemMailSetting>
  onSaved: (setting: Setting<SystemMailSetting>) => void
  onState: (state: SectionState) => void
}) {
  const t = useT()
  const id = useId()
  const offlineReason = useOfflineReason()
  const administrator = useAdministratorAddress(null)
  const stored = setting.value
  // Without a user name the server sends without signing in, whatever password may still be stored.
  const storedMode: SignInMode = (stored.username ?? '') === '' ? 'none' : 'password'
  const [from, setFrom] = useState(stored.address ?? '')
  const [smtp, setSmtp] = useState<ServerEndpoint>(stored.smtp?.host ? stored.smtp : emptyEndpoint('smtp'))
  const [mode, setMode] = useState<SignInMode>(storedMode)
  const [username, setUsername] = useState(stored.username ?? '')
  const [password, setPassword] = useState('')
  const [replacing, setReplacing] = useState(!stored.passwordSet)
  const [testing, setTesting] = useState(false)
  const [test, setTest] = useState<SenderTest | null>(null)
  // Set by Enter on an incomplete form: the fields still missing are marked from then on.
  const [showMissing, setShowMissing] = useState(false)
  const title = t('admin.settings.systemMail.title')
  const { save, busy, error, field } = useSettingSave('systemMail', title, onSaved)

  const dirty =
    from.trim() !== (stored.address ?? '') ||
    !same(smtp, stored.smtp) ||
    mode !== storedMode ||
    (mode === 'password' && (username.trim() !== (stored.username ?? '') || password !== ''))
  const missingFrom = from.trim() === ''
  const missingHost = smtp.host.trim() === ''
  const incomplete: TranslationKey | null =
    missingFrom && missingHost
      ? 'admin.settings.systemMail.needBoth'
      : missingFrom
        ? 'admin.settings.systemMail.needFrom'
        : missingHost
          ? 'admin.settings.systemMail.needHost'
          : !endpointPortValid(smtp)
            ? 'admin.settings.systemMail.needPort'
            : null
  const complete = incomplete === null && endpointComplete(smtp)
  const heldBy = incomplete === null ? undefined : t(incomplete)
  useEffect(() => onState({ dirty, busy, reason: heldBy }), [dirty, busy, heldBy, onState])
  const portMissing = !missingHost && !endpointPortValid(smtp)
  const fromMarked = showMissing && missingFrom
  const smtpMarked: 'host' | 'port' | undefined = !showMissing ? undefined : missingHost ? 'host' : portMissing ? 'port' : undefined
  // Signing in over a plain connection sends the password as it is.
  const plainPassword = mode === 'password' && smtp.tls === 'none' && (password !== '' || (stored.passwordSet && !replacing))

  /** The form as `PUT` and the test take it: no sign-in sends no user name and drops any password. */
  function body(): SystemMailUpdate {
    if (mode === 'none') return { address: from.trim(), smtp, username: '', password: '' }
    return {
      address: from.trim(),
      smtp,
      username: username.trim(),
      ...(replacing && password !== '' ? { password } : {}),
    }
  }
  // A test speaks for the values it was sent with; a change hides its answer.
  const current = JSON.stringify(body())
  const shownTest = test !== null && test.sent === current ? test : null

  function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!dirty) return
    if (!complete) {
      setShowMissing(true)
      const first = missingFrom ? `${id}-from` : missingHost ? `${id}-smtp-host` : `${id}-smtp-port`
      document.getElementById(first)?.focus()
      return
    }
    void save(body())
  }

  async function runTest() {
    const sent = body()
    const key = JSON.stringify(sent)
    setTesting(true)
    setTest(null)
    try {
      await testSystemMail(sent)
      setTest({ sent: key, ok: true })
    } catch (err) {
      const text =
        err instanceof ApiError && err.code === 'system_mail_failed' && err.stage !== undefined
          ? t(STAGE_TEXT[err.stage])
          : adminErrorText(err, 'admin.settings.systemMail.testFailed')
      setTest({ sent: key, ok: false, text })
    } finally {
      setTesting(false)
    }
  }

  const fields: Record<string, string> = {
    address: `${id}-from`,
    smtp: `${id}-smtp-host`,
    'smtp.host': `${id}-smtp-host`,
    'smtp.port': `${id}-smtp-port`,
    username: `${id}-username`,
    password: `${id}-password`,
  }

  return (
    <form id={MAIL_FORMS.systemMail} noValidate onSubmit={handleSubmit}>
      <SettingCard
        id={id}
        title={title}
        description={t('admin.settings.systemMail.description')}
        unset={(stored.address ?? '') === ''}
        effect={t('admin.settings.systemMail.effect')}
        warnUnset
        error={error}
        errorField={field}
        fieldId={(name) => fields[name]}
      >
        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${id}-from`}>{t('admin.settings.systemMail.from')}</Label>
          <Input
            id={`${id}-from`}
            dir="ltr"
            autoComplete="off"
            spellCheck={false}
            placeholder="Mail <no-reply@example.com>"
            value={from}
            disabled={busy}
            aria-invalid={fromMarked || undefined}
            aria-describedby={fromMarked ? `${id}-from-error` : undefined}
            onChange={(event) => setFrom(event.target.value)}
          />
          {fromMarked && (
            <p id={`${id}-from-error`} className="text-sm text-destructive">
              {t('admin.settings.systemMail.needFrom')}
            </p>
          )}
        </div>
        <div className="flex flex-col gap-1.5">
          <EndpointFields
            id={`${id}-smtp`}
            part="smtp"
            value={smtp}
            onChange={setSmtp}
            disabled={busy}
            invalid={smtpMarked}
            describedBy={`${id}-smtp-error`}
          />
          {smtpMarked !== undefined && (
            <p id={`${id}-smtp-error`} className="text-sm text-destructive">
              {t(smtpMarked === 'host' ? 'admin.settings.systemMail.needHost' : 'admin.settings.systemMail.needPort')}
            </p>
          )}
        </div>
        <div className="flex flex-col gap-1.5">
          <span id={`${id}-signin`} className="text-sm font-medium">
            {t('admin.settings.systemMail.signIn')}
          </span>
          <Segmented
            labelledBy={`${id}-signin`}
            value={mode}
            options={[
              { value: 'password', label: t('admin.settings.systemMail.withPassword') },
              { value: 'none', label: t('admin.settings.systemMail.noSignIn') },
            ]}
            onChange={setMode}
          />
        </div>
        {mode === 'password' && (
          <div className="grid gap-4 sm:grid-cols-2">
            <div className="flex min-w-0 flex-col gap-1.5">
              <Label htmlFor={`${id}-username`}>{t('auth.credentials.username')}</Label>
              <Input
                id={`${id}-username`}
                dir="ltr"
                autoComplete="off"
                spellCheck={false}
                value={username}
                disabled={busy}
                onChange={(event) => setUsername(event.target.value)}
              />
            </div>
            <div className="flex min-w-0 flex-col gap-1.5">
              <Label htmlFor={`${id}-password`}>{t('auth.fields.password')}</Label>
              {replacing ? (
                <div className="flex gap-2">
                  <Input
                    id={`${id}-password`}
                    type="password"
                    autoComplete="new-password"
                    className="min-w-0 flex-1"
                    value={password}
                    disabled={busy}
                    onChange={(event) => setPassword(event.target.value)}
                  />
                  {stored.passwordSet && (
                    <Button
                      type="button"
                      variant="ghost"
                      onClick={() => {
                        setReplacing(false)
                        setPassword('')
                      }}
                    >
                      {t('common.cancel')}
                    </Button>
                  )}
                </div>
              ) : (
                <div className="flex h-8 items-center gap-3 pointer-coarse:h-11">
                  <span id={`${id}-password`} className="flex-1 text-sm text-muted-foreground">
                    {t('admin.settings.passwordSet')}
                  </span>
                  <Button type="button" variant="outline" size="sm" onClick={() => setReplacing(true)}>
                    {t('admin.providers.replace')}
                  </Button>
                </div>
              )}
            </div>
          </div>
        )}
        {plainPassword && (
          <Notice tone="warning" role="status">
            {t('admin.settings.systemMail.plainPassword')}
          </Notice>
        )}
        {/* Send test tries the sender as typed, before or after saving. */}
        <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
              <UnavailableIf reason={offlineReason ?? (incomplete === null ? undefined : t(incomplete))}>
                <Button type="button" variant="outline" disabled={testing} onClick={() => void runTest()}>
                  {testing ? t('admin.settings.systemMail.sending') : t('admin.settings.systemMail.sendTest')}
                </Button>
              </UnavailableIf>
              {shownTest?.ok === true && (
                <p role="status" className="basis-full text-sm break-words text-success">
                  {administrator
                    ? t('admin.settings.systemMail.testSent', { address: administrator })
                    : t('admin.settings.systemMail.testSentAnywhere')}
                </p>
              )}
              {shownTest?.ok === false && (
                <Notice tone="danger" className="basis-full">
                  {shownTest.text}
                </Notice>
              )}
        </div>
      </SettingCard>
    </form>
  )
}

function AdminHostsCard({
  setting,
  webmailUrl,
  onSaved,
}: {
  setting: Setting<{ hosts: string[] }>
  webmailUrl: string
  onSaved: (setting: Setting<{ hosts: string[] }>) => void
}) {
  const t = useT()
  const id = useId()
  const info = useAppInfo()
  const addresses = info?.publicAddresses
  const rules: HostRules = {
    bundled: info?.bundled === true,
    webmailHosts: [hostOf(webmailUrl), hostOf(info?.webmailUrl)].filter((host) => host !== null),
  }
  const [hosts, setHosts] = useState<string[]>(setting.value.hosts ?? [])
  const [confirming, setConfirming] = useState<string | null>(null)
  const title = t('admin.settings.adminHosts.title')
  const { save, busy, error, field } = useSettingSave('adminHosts', title, onSaved, (err, sent) => hostsErrorText(err, sent.hosts))
  const dirty = !same(hosts, setting.value.hosts ?? [])
  const empty = hosts.length === 0

  return (
    <form
      noValidate
      onSubmit={(event) => {
        event.preventDefault()
        if (empty || !dirty) return
        // A list without the host in use stops the admin app opening here: asked first.
        const missing = leftOutHost(hosts, rules)
        if (missing !== null) setConfirming(missing)
        else void save({ hosts })
      }}
    >
      <SettingCard
        id={id}
        title={title}
        unset={(setting.value.hosts ?? []).length === 0}
        bare
        error={error}
        errorField={field}
        footer={
          <SaveButton busy={busy} dirty={dirty} reason={empty ? t('admin.setup.hosts.needOne') : undefined} />
        }
      >
        <h2 className="text-base font-semibold">{t('admin.hosts.names')}</h2>
        <AdminHostsField hosts={hosts} rules={rules} onChange={setHosts} disabled={busy} />
        <AdminHostRecords hosts={hosts} addresses={addresses} heading="h3" />
        {/* The list as edited, so a new address is checked before it is saved, when it matters. */}
        <AdminHostReach hosts={hosts} heading="h3" />
      </SettingCard>
      <LeaveOutDialog
        host={confirming}
        hosts={hosts}
        onConfirm={async () => {
          // The card shows a failure, as for any other save.
          await save({ hosts })
        }}
        onClose={() => setConfirming(null)}
      />
    </form>
  )
}
