/**
 * The admin app's Settings pages, one per group (Access, Mail, Admin app): what the server file
 * holds, set here instead, one card per setting. Each card says where its value comes from; one set here
 * wins over the file's and applies at once, and Reset goes back to the file's value or the default.
 * Passwords are only ever replaced, never shown. Keys has a page of its own (`keys-card.tsx`). Enter
 * saves a card only once something changed, and sign-in lists that would refuse the administrator
 * saving them can't be saved.
 */
import { useEffect, useId, useState, type FormEvent, type ReactNode } from 'react'
import { useLocation } from 'react-router'
import { PlusIcon } from 'lucide-react'
import { ApiError, getSettings, resetSetting, testSystemMail } from '@imapio/api'
import type {
  AccessLists,
  AssistantsSetting,
  OperatorSettingKey,
  OperatorSettings,
  ServerEndpoint,
  Setting,
  SettingSource,
  SystemMailSetting,
  SystemMailUpdate,
} from '@imapio/api/types'
import { Button } from '@imapio/ui/components/button'
import { Input } from '@imapio/ui/components/input'
import { Label } from '@imapio/ui/components/label'
import { Notice } from '@imapio/ui/components/notice'
import { Skeleton } from '@imapio/ui/components/skeleton'
import { Switch } from '@imapio/ui/components/switch'
import { UnavailableIf } from '@imapio/ui/components/unavailable'
import { AdminLoadError, Page, PageHeader } from '@/sections/admin-shared'
import { MailServersCard } from '@/sections/settings-mail-servers'
import { SettingCard, TakeOverButton } from '@/sections/settings-card'
import { useSettingSave } from '@/sections/settings-save'
import { EndpointFields } from '@/server-fields'
import { emptyEndpoint, endpointComplete, endpointPortValid } from '@/server-endpoint'
import { useAdministratorAddress } from '@/setup/setup-address'
import { adminErrorText } from '@/use-admin'
import { PatternList } from '@/pattern-list'
import { refusingList } from '@/patterns'
import { AdminHostReach, AdminHostRecords, AdminHostsField, LeaveOutDialog } from '@/admin-hosts'
import { hostOf, hostsErrorText, leftOutHost, type HostRules } from '@/admin-host-rules'
import { Segmented } from '@/sections/admin-shared'
import { useAppInfo, useBundled } from '@/app-info-state'
import { useDomains } from '@/domains-state'
import { useAdminLoad } from '@/use-admin'
import { useOfflineReason } from '@/offline'
import { useT, type TranslationKey } from '@/i18n'

type SettingsGroup = 'access' | 'mail' | 'adminApp'

const TITLES: Record<SettingsGroup, TranslationKey> = {
  access: 'admin.settings.group.access',
  mail: 'admin.settings.group.mail',
  adminApp: 'admin.settings.group.adminApp',
}

export function AccessSettingsSection() {
  return <SettingsPage group="access" />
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

  function update<K extends OperatorSettingKey>(key: K, setting: OperatorSettings[K]) {
    setSaved((previous) => ({ ...previous, [key]: setting }))
  }

  /** Back to the file's value or the default, which only a fresh load can tell. */
  async function reset(key: OperatorSettingKey) {
    await resetSetting(key)
    const fresh = await getSettings()
    update(key, fresh[key])
  }

  let cards: ReactNode = null
  if (settings !== null && group === 'access') {
    cards = (
      <>
        <AccessCard
          key={`signIn-${JSON.stringify(settings.signIn)}`}
          settingKey="signIn"
          title="admin.settings.signIn.title"
          setting={settings.signIn}
          onSaved={(next) => update('signIn', next)}
          onReset={() => reset('signIn')}
        />
        <AccessCard
          key={`addAccount-${JSON.stringify(settings.addAccount)}`}
          settingKey="addAccount"
          title="admin.settings.addAccount.title"
          setting={settings.addAccount}
          onSaved={(next) => update('addAccount', next)}
          onReset={() => reset('addAccount')}
        />
        <AssistantsCard
          key={`assistants-${JSON.stringify(settings.assistants)}`}
          setting={settings.assistants}
          onSaved={(next) => update('assistants', next)}
          onReset={() => reset('assistants')}
        />
      </>
    )
  } else if (settings !== null && group === 'mail') {
    cards = (
      <>
        <WebmailCard
          key={`webmail-${JSON.stringify(settings.webmail)}`}
          setting={settings.webmail}
          onSaved={(next) => update('webmail', next)}
          onReset={() => reset('webmail')}
        />
        <SystemMailCard
          key={`systemMail-${JSON.stringify(settings.systemMail)}`}
          setting={settings.systemMail}
          onSaved={(next) => update('systemMail', next)}
          onReset={() => reset('systemMail')}
        />
        <MailServersCard setting={settings.mailServers} onSaved={(next) => update('mailServers', next)} onReset={() => reset('mailServers')} />
      </>
    )
  } else if (settings !== null) {
    cards = (
      <AdminHostsCard
        key={`adminHosts-${JSON.stringify(settings.adminHosts)}`}
        setting={settings.adminHosts}
        webmailUrl={settings.webmail.value.url}
        onSaved={(next) => update('adminHosts', next)}
        onReset={() => reset('adminHosts')}
      />
    )
  }

  return (
    <Page width="form">
      <PageHeader title={t(TITLES[group])} />

      {error !== null && <AdminLoadError error={error} fallback="admin.settings.loadFailed" onRetry={reload} />}

      {settings === null && error === null && (
        <div className="flex flex-col gap-4" role="status">
          <span className="sr-only">{t('admin.loading')}</span>
          {Array.from({ length: 2 }).map((_, i) => (
            <Skeleton key={i} className="h-40 w-full rounded-xl" />
          ))}
        </div>
      )}

      {cards !== null && <div className="flex flex-col gap-6">{cards}</div>}
    </Page>
  )
}

/** Save, unavailable while offline, until something changed, or for `reason`, each said. */
function SaveButton({ busy, dirty, reason }: { busy: boolean; dirty: boolean; reason?: string }) {
  const t = useT()
  const offlineReason = useOfflineReason()
  return (
    <UnavailableIf reason={offlineReason ?? (dirty ? reason : t('admin.settings.noChanges'))}>
      <Button type="submit" disabled={busy}>
        {busy ? t('admin.saving') : t('admin.save')}
      </Button>
    </UnavailableIf>
  )
}

/** A value from the server file, unchanged, is taken over by Set here; anything else is saved. */
function SaveOrTakeOver({
  source,
  busy,
  dirty,
  reason,
  onTakeOver,
}: {
  source: SettingSource
  busy: boolean
  dirty: boolean
  reason?: string
  onTakeOver: () => void
}) {
  if (source === 'file' && !dirty) return <TakeOverButton busy={busy} onClick={onTakeOver} />
  return <SaveButton busy={busy} dirty={dirty} reason={reason} />
}

function same(a: unknown, b: unknown): boolean {
  return JSON.stringify(a) === JSON.stringify(b)
}

/** What an allow or block entry looks like; addresses and domains, not words to translate. */
const PATTERN_EXAMPLE = 'example.com, *.example.net, alice@example.org'

/** The same for the sign-in and add-account lists, in the order people meet them. */
const PLAIN_EXAMPLE = 'example.com, *.example.org, alice@example.net'

/**
 * The list that would refuse the signed-in administrator if `lists` were saved for sign-in, with the
 * bundled server's domains allowed as the server allows them; `null` while who they are, or those
 * domains, aren't known yet.
 */
function useLockout(lists: AccessLists, check: boolean): 'allow' | 'block' | null {
  const address = useAdministratorAddress(null)
  const bundled = useBundled()
  const domains = useDomains().data
  if (!check || address === null || address === '' || bundled === undefined) return null
  if (bundled && domains === null) return null
  return refusingList(lists, address, bundled ? (domains ?? []).map((entry) => entry.domain) : [])
}

function AccessCard({
  settingKey,
  title,
  setting,
  onSaved,
  onReset,
}: {
  settingKey: 'signIn' | 'addAccount'
  title: TranslationKey
  setting: Setting<AccessLists>
  onSaved: (setting: Setting<AccessLists>) => void
  onReset: () => Promise<void>
}) {
  const t = useT()
  const id = useId()
  const [value, setValue] = useState<AccessLists>(setting.value)
  const [refused, setRefused] = useState({ allow: false, block: false })
  const { save, busy, error, field, code, clearError } = useSettingSave(settingKey, t(title), onSaved)
  // "Only these" stays chosen while its list is being filled, though an empty list saves as anyone.
  const [only, setOnly] = useState(setting.value.allow.length > 0)
  const [exceptOpen, setExceptOpen] = useState(false)
  const ownDomains = (useDomains().data ?? []).map((entry) => entry.domain)
  const dirty = !same(value, setting.value)
  // Only sign-in can lock the administrator out; the server refuses such a save too.
  const lockout = useLockout(value, settingKey === 'signIn')
  const serverLockout = code === 'signin_locks_you_out' && (field === 'allow' || field === 'block') ? field : null
  const lockedList = lockout ?? serverLockout
  let reason: string | undefined
  if (refused.allow || refused.block) reason = t('admin.patterns.fixEntry')
  else if (lockout !== null) reason = t('admin.settings.locksYouOut')
  else if (only && value.allow.length === 0) reason = t('admin.settings.access.addOne')

  function change(next: AccessLists) {
    setValue(next)
    if (serverLockout !== null) clearError()
  }

  return (
    <form
      noValidate
      onSubmit={(event) => {
        event.preventDefault()
        if (dirty && reason === undefined) void save(value)
      }}
    >
      <SettingCard
        id={id}
        title={t(title)}
        source={setting.source}
        fileSet={setting.fileSet}
        error={serverLockout === null ? error : null}
        errorField={field}
        onReset={onReset}
        footer={<SaveOrTakeOver source={setting.source} busy={busy} dirty={dirty} reason={reason} onTakeOver={() => void save(setting.value)} />}
      >
        <Segmented
          label={t(title)}
          value={only ? 'only' : 'any'}
          disabled={busy}
          options={[
            { value: 'any', label: t(settingKey === 'signIn' ? 'admin.settings.access.anyone' : 'admin.settings.access.anyAccount') },
            { value: 'only', label: t('admin.settings.access.onlyThese') },
          ]}
          onChange={(choice) => {
            if (choice === 'any') {
              setOnly(false)
              change({ ...value, allow: [] })
              return
            }
            setOnly(true)
            // A fresh "Only these" starts from this install's own mail domains.
            if (value.allow.length === 0 && ownDomains.length > 0) change({ ...value, allow: ownDomains })
          }}
        />
        {only && (
          <PatternList
            label={t('admin.settings.access.entries')}
            context={t(title)}
            values={value.allow}
            onChange={(allow) => change({ ...value, allow })}
            invalidText={t('admin.patterns.invalid')}
            placeholder={PLAIN_EXAMPLE}
            error={lockedList === 'allow' ? t('admin.settings.locksYouOut') : undefined}
            onInvalidChange={(entry) => setRefused((previous) => ({ ...previous, allow: entry }))}
            disabled={busy}
          />
        )}
        {exceptOpen || value.block.length > 0 ? (
          <PatternList
            label={t('admin.settings.access.except')}
            context={t(title)}
            values={value.block}
            onChange={(block) => change({ ...value, block })}
            invalidText={t('admin.patterns.invalid')}
            placeholder={PLAIN_EXAMPLE}
            autoFocus={exceptOpen && value.block.length === 0}
            error={lockedList === 'block' ? t('admin.settings.locksYouOut') : undefined}
            onInvalidChange={(entry) => setRefused((previous) => ({ ...previous, block: entry }))}
            disabled={busy}
          />
        ) : (
          <Button type="button" variant="outline" className="self-start pointer-coarse:min-h-11" disabled={busy} onClick={() => setExceptOpen(true)}>
            <PlusIcon data-icon="inline-start" />
            {t('admin.settings.access.addExceptions')}
          </Button>
        )}
      </SettingCard>
    </form>
  )
}

function AccessFields({
  value,
  onChange,
  context,
  onRefusedChange,
  lockedList = null,
  disabled,
  disabledReason,
  emptyAllow,
}: {
  value: AccessLists
  onChange: (value: AccessLists) => void
  /** The card's title, so each list's name says whose it is. */
  context: string
  /** A list's field holds an entry it refused, or no longer does. */
  onRefusedChange?: (list: 'allow' | 'block', refused: boolean) => void
  /** The list that would sign the administrator out, said under it. */
  lockedList?: 'allow' | 'block' | null
  disabled?: boolean
  disabledReason?: string
  /** What an empty Allow means here, when not "Anyone". */
  emptyAllow?: string
}) {
  const t = useT()
  const lockedText = t('admin.settings.locksYouOut')
  return (
    <>
      <PatternList
        label={t('admin.settings.allow')}
        context={context}
        values={value.allow}
        onChange={(allow) => onChange({ ...value, allow })}
        emptyText={emptyAllow ?? t('admin.settings.allowEmpty')}
        invalidText={t('admin.patterns.invalid')}
        placeholder={PATTERN_EXAMPLE}
        error={lockedList === 'allow' ? lockedText : undefined}
        onInvalidChange={(refused) => onRefusedChange?.('allow', refused)}
        disabled={disabled}
        disabledReason={disabledReason}
      />
      <PatternList
        label={t('admin.settings.block')}
        context={context}
        values={value.block}
        onChange={(block) => onChange({ ...value, block })}
        emptyText={t('admin.settings.blockEmpty')}
        invalidText={t('admin.patterns.invalid')}
        placeholder={PATTERN_EXAMPLE}
        hint={t('admin.settings.blockWins')}
        error={lockedList === 'block' ? lockedText : undefined}
        onInvalidChange={(refused) => onRefusedChange?.('block', refused)}
        disabled={disabled}
        disabledReason={disabledReason}
      />
    </>
  )
}

function AssistantsCard({
  setting,
  onSaved,
  onReset,
}: {
  setting: Setting<AssistantsSetting>
  onSaved: (setting: Setting<AssistantsSetting>) => void
  onReset: () => Promise<void>
}) {
  const t = useT()
  const id = useId()
  const [value, setValue] = useState<AssistantsSetting>(setting.value)
  const [refused, setRefused] = useState({ allow: false, block: false })
  const title = t('admin.settings.assistants.title')
  const { save, busy, error, field } = useSettingSave('assistants', title, onSaved)
  const dirty = !same(value, setting.value)
  const reason = refused.allow || refused.block ? t('admin.patterns.fixEntry') : undefined

  return (
    <form
      noValidate
      onSubmit={(event) => {
        event.preventDefault()
        if (dirty && reason === undefined) void save(value)
      }}
    >
      <SettingCard
        id={id}
        title={title}
        source={setting.source}
        fileSet={setting.fileSet}
        error={error}
        errorField={field}
        onReset={onReset}
        footer={<SaveOrTakeOver source={setting.source} busy={busy} dirty={dirty} reason={reason} onTakeOver={() => void save(setting.value)} />}
      >
        {/* The label is part of the target, so a finger has the whole row to hit. */}
        <div className="flex items-center gap-3 pointer-coarse:min-h-11">
          <Switch
            id={`${id}-enabled`}
            checked={value.enabled}
            disabled={busy}
            onCheckedChange={(enabled: boolean) => setValue({ ...value, enabled })}
          />
          <Label htmlFor={`${id}-enabled`} className="pointer-coarse:min-h-11 pointer-coarse:flex-1">
            {t('admin.settings.assistants.connect')}
          </Label>
        </div>
        {/* Off, no assistant connects: the lists stay in view, unusable, saying why. */}
        <AccessFields
          value={{ allow: value.allow, block: value.block }}
          context={title}
          onChange={(lists) => setValue({ ...value, ...lists })}
          onRefusedChange={(list, entry) => setRefused((previous) => ({ ...previous, [list]: entry }))}
          disabled={busy || !value.enabled}
          disabledReason={value.enabled ? undefined : t('admin.settings.assistants.off')}
          emptyAllow={value.enabled ? undefined : t('admin.settings.assistants.noOne')}
        />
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

function WebmailCard({
  setting,
  onSaved,
  onReset,
}: {
  setting: Setting<{ url: string }>
  onSaved: (setting: Setting<{ url: string }>) => void
  onReset: () => Promise<void>
}) {
  const t = useT()
  const id = useId()
  const stored = setting.value.url ?? ''
  const [url, setUrl] = useState(stored)
  const [invalid, setInvalid] = useState(false)
  const title = t('admin.settings.webmail.title')
  const { save, busy, error, field } = useSettingSave('webmail', title, onSaved)
  const dirty = url.trim() !== stored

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
    <form noValidate onSubmit={handleSubmit}>
      <SettingCard
        id={id}
        anchor="webmail"
        title={title}
        source={setting.source}
        fileSet={setting.fileSet}
        unset={stored === ''}
        effect={t('admin.settings.webmail.effect')}
        warnUnset
        error={error}
        errorField={field}
        fieldId={() => `${id}-url`}
        onReset={onReset}
        footer={<SaveOrTakeOver source={setting.source} busy={busy} dirty={dirty} onTakeOver={() => void save({ url: stored })} />}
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
  onReset,
}: {
  setting: Setting<SystemMailSetting>
  onSaved: (setting: Setting<SystemMailSetting>) => void
  onReset: () => Promise<void>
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
    <form noValidate onSubmit={handleSubmit}>
      <SettingCard
        id={id}
        title={title}
        source={setting.source}
        fileSet={setting.fileSet}
        unset={(stored.address ?? '') === ''}
        effect={t('admin.settings.systemMail.effect')}
        warnUnset
        error={error}
        errorField={field}
        fieldId={(name) => fields[name]}
        onReset={onReset}
        footer={
          <>
            <SaveOrTakeOver
              source={setting.source}
              busy={busy}
              dirty={dirty}
              reason={incomplete === null ? undefined : t(incomplete)}
              onTakeOver={() => void save(body())}
            />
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
          </>
        }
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
      </SettingCard>
    </form>
  )
}

function AdminHostsCard({
  setting,
  webmailUrl,
  onSaved,
  onReset,
}: {
  setting: Setting<{ hosts: string[] }>
  webmailUrl: string
  onSaved: (setting: Setting<{ hosts: string[] }>) => void
  onReset: () => Promise<void>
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
        source={setting.source}
        fileSet={setting.fileSet}
        unset={(setting.value.hosts ?? []).length === 0}
        error={error}
        errorField={field}
        onReset={onReset}
        footer={
          <SaveOrTakeOver
            source={setting.source}
            busy={busy}
            dirty={dirty}
            reason={empty ? t('admin.setup.hosts.needOne') : undefined}
            onTakeOver={() => void save({ hosts: setting.value.hosts ?? [] })}
          />
        }
      >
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
