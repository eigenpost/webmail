/**
 * The admin app's Settings page: what the operator file holds, set here instead, one card per setting.
 * Each says where its value comes from; one set here wins over the file's and applies at once, and
 * Reset goes back to the file's value or the default. Passwords are only ever replaced, never shown.
 * The keys that seal stored secrets end the page.
 */
import { useId, useState, type FormEvent } from 'react'
import { getSettings, resetSetting } from '@imapio/api'
import type {
  AccessLists,
  AssistantsSetting,
  OperatorSettingKey,
  OperatorSettings,
  ServerEndpoint,
  Setting,
  SystemMailSetting,
} from '@imapio/api/types'
import { Button } from '@imapio/ui/components/button'
import { Input } from '@imapio/ui/components/input'
import { Label } from '@imapio/ui/components/label'
import { Skeleton } from '@imapio/ui/components/skeleton'
import { Switch } from '@imapio/ui/components/switch'
import { UnavailableIf } from '@imapio/ui/components/unavailable'
import { AdminLoadError, Page, PageHeader } from '@/sections/admin-shared'
import { MailServersCard } from '@/sections/settings-mail-servers'
import { SettingCard } from '@/sections/settings-card'
import { useSettingSave } from '@/sections/settings-save'
import { KeysCard } from '@/sections/keys-card'
import { EndpointFields } from '@/server-fields'
import { endpointComplete } from '@/server-endpoint'
import { PatternList } from '@/pattern-list'
import { isHostName } from '@/patterns'
import { useAdminLoad } from '@/use-admin'
import { useOfflineReason } from '@/offline'
import { useT, type TranslationKey } from '@/i18n'

export function SettingsSection() {
  const t = useT()
  const { data, error, reload } = useAdminLoad(getSettings)
  // Each card's saves land here, so one card saving never resets what another has unsaved.
  const [saved, setSaved] = useState<Partial<OperatorSettings>>({})
  const settings = data === null ? null : { ...data, ...saved }

  function update<K extends OperatorSettingKey>(key: K, setting: OperatorSettings[K]) {
    setSaved((previous) => ({ ...previous, [key]: setting }))
  }

  /** Back to the file's value or the default, which only a fresh load can tell. */
  async function reset(key: OperatorSettingKey) {
    await resetSetting(key)
    const fresh = await getSettings()
    update(key, fresh[key])
  }

  return (
    <Page width="form">
      <PageHeader title={t('admin.section.settings')} />

      {error !== null && <AdminLoadError error={error} fallback="admin.settings.loadFailed" onRetry={reload} />}

      {settings === null && error === null && (
        <div className="flex flex-col gap-4" role="status">
          <span className="sr-only">{t('admin.loading')}</span>
          {Array.from({ length: 3 }).map((_, i) => (
            <Skeleton key={i} className="h-40 w-full rounded-xl" />
          ))}
        </div>
      )}

      {settings !== null && (
        <div className="flex flex-col gap-4">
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
          <MailServersCard
            setting={settings.mailServers}
            onSaved={(next) => update('mailServers', next)}
            onReset={() => reset('mailServers')}
          />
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
          <AdminHostsCard
            key={`adminHosts-${JSON.stringify(settings.adminHosts)}`}
            setting={settings.adminHosts}
            onSaved={(next) => update('adminHosts', next)}
            onReset={() => reset('adminHosts')}
          />
        </div>
      )}

      <KeysCard />
    </Page>
  )
}

/** Save, unavailable while offline. */
function SaveButton({ busy, dirty }: { busy: boolean; dirty: boolean }) {
  const t = useT()
  const offlineReason = useOfflineReason()
  return (
    <UnavailableIf reason={offlineReason}>
      <Button type="submit" disabled={busy || !dirty}>
        {busy ? t('admin.saving') : t('admin.save')}
      </Button>
    </UnavailableIf>
  )
}

function same(a: unknown, b: unknown): boolean {
  return JSON.stringify(a) === JSON.stringify(b)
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
  const { save, busy, error } = useSettingSave(settingKey, t(title), onSaved)
  const dirty = !same(value, setting.value)

  return (
    <form
      noValidate
      onSubmit={(event) => {
        event.preventDefault()
        void save(value)
      }}
    >
      <SettingCard
        id={id}
        title={t(title)}
        source={setting.source}
        error={error}
        onReset={onReset}
        footer={<SaveButton busy={busy} dirty={dirty} />}
      >
        <AccessFields value={value} onChange={setValue} disabled={busy} />
      </SettingCard>
    </form>
  )
}

function AccessFields({ value, onChange, disabled }: { value: AccessLists; onChange: (value: AccessLists) => void; disabled?: boolean }) {
  const t = useT()
  return (
    <>
      <PatternList
        label={t('admin.settings.allow')}
        values={value.allow}
        onChange={(allow) => onChange({ ...value, allow })}
        placeholder="example.com"
        invalidText={t('admin.patterns.invalid')}
        disabled={disabled}
      />
      <PatternList
        label={t('admin.settings.block')}
        values={value.block}
        onChange={(block) => onChange({ ...value, block })}
        placeholder="alice@example.com"
        invalidText={t('admin.patterns.invalid')}
        disabled={disabled}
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
  const title = t('admin.settings.assistants.title')
  const { save, busy, error } = useSettingSave('assistants', title, onSaved)
  const dirty = !same(value, setting.value)

  return (
    <form
      noValidate
      onSubmit={(event) => {
        event.preventDefault()
        void save(value)
      }}
    >
      <SettingCard id={id} title={title} source={setting.source} error={error} onReset={onReset} footer={<SaveButton busy={busy} dirty={dirty} />}>
        <div className="flex items-center gap-3">
          <Switch
            id={`${id}-enabled`}
            checked={value.enabled}
            disabled={busy}
            onCheckedChange={(enabled: boolean) => setValue({ ...value, enabled })}
          />
          <Label htmlFor={`${id}-enabled`}>{t('admin.settings.assistants.enabled')}</Label>
        </div>
        <AccessFields
          value={{ allow: value.allow, block: value.block }}
          onChange={(lists) => setValue({ ...value, ...lists })}
          disabled={busy || !value.enabled}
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
  const { save, busy, error } = useSettingSave('webmail', title, onSaved)

  function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const trimmed = url.trim()
    if (webmailUrlProblem(trimmed)) {
      setInvalid(true)
      return
    }
    void save({ url: trimmed })
  }

  return (
    <form noValidate onSubmit={handleSubmit}>
      <SettingCard
        id={id}
        title={title}
        source={setting.source}
        error={error}
        onReset={onReset}
        footer={<SaveButton busy={busy} dirty={url.trim() !== stored} />}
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
  const stored = setting.value
  const [address, setAddress] = useState(stored.address ?? '')
  const [smtp, setSmtp] = useState<ServerEndpoint>(stored.smtp ?? { host: '', port: 587, tls: 'starttls' })
  const [username, setUsername] = useState(stored.username ?? '')
  const [password, setPassword] = useState('')
  const [replacing, setReplacing] = useState(!stored.passwordSet)
  const title = t('admin.settings.systemMail.title')
  const { save, busy, error } = useSettingSave('systemMail', title, onSaved)

  const dirty =
    address.trim() !== (stored.address ?? '') || !same(smtp, stored.smtp) || username.trim() !== (stored.username ?? '') || password !== ''
  const complete = address.trim() !== '' && endpointComplete(smtp)

  function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!complete) return
    void save({
      address: address.trim(),
      smtp,
      username: username.trim(),
      ...(replacing && password !== '' ? { password } : {}),
    })
  }

  return (
    <form noValidate onSubmit={handleSubmit}>
      <SettingCard
        id={id}
        title={title}
        source={setting.source}
        error={error}
        onReset={onReset}
        footer={<SaveButton busy={busy} dirty={dirty && complete} />}
      >
        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${id}-address`}>{t('admin.settings.systemMail.address')}</Label>
          <Input
            id={`${id}-address`}
            type="email"
            dir="ltr"
            autoComplete="off"
            spellCheck={false}
            placeholder="noreply@example.com"
            value={address}
            disabled={busy}
            onChange={(event) => setAddress(event.target.value)}
          />
        </div>
        <EndpointFields part="smtp" value={smtp} onChange={setSmtp} disabled={busy} />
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
              <div className="flex h-8 items-center gap-3">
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
      </SettingCard>
    </form>
  )
}

function AdminHostsCard({
  setting,
  onSaved,
  onReset,
}: {
  setting: Setting<{ hosts: string[] }>
  onSaved: (setting: Setting<{ hosts: string[] }>) => void
  onReset: () => Promise<void>
}) {
  const t = useT()
  const id = useId()
  const [hosts, setHosts] = useState<string[]>(setting.value.hosts ?? [])
  const title = t('admin.settings.adminHosts.title')
  const { save, busy, error } = useSettingSave('adminHosts', title, onSaved)
  const dirty = !same(hosts, setting.value.hosts ?? [])
  const empty = hosts.length === 0

  return (
    <form
      noValidate
      onSubmit={(event) => {
        event.preventDefault()
        if (!empty) void save({ hosts })
      }}
    >
      <SettingCard
        id={id}
        title={title}
        source={setting.source}
        error={error}
        onReset={onReset}
        footer={
          <>
            <SaveButton busy={busy} dirty={dirty && !empty} />
            {empty && <span className="text-xs text-muted-foreground">{t('admin.setup.hosts.needOne')}</span>}
          </>
        }
      >
        <PatternList
          label={t('admin.settings.adminHosts.names')}
          values={hosts}
          onChange={setHosts}
          valid={isHostName}
          placeholder="admin.example.com"
          invalidText={t('admin.patterns.invalidHost')}
          disabled={busy}
        />
      </SettingCard>
    </form>
  )
}
