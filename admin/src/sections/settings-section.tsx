/**
 * The admin app's Settings pages, one per group (Assistants, Mail, Admin app), one card per setting. Each
 * card's fields start from the value in force, and a save applies at once. Keys and System emails have
 * pages of their own (`keys-section.tsx`, `system-emails-section.tsx`), and the sign-in and add-account
 * lists are on Access. Enter saves a card only once something changed.
 */
import { useCallback, useEffect, useId, useState, type FormEvent, type ReactNode } from 'react'
import { useLocation } from 'react-router'
import { getSettings } from '@eigenpost/api'
import type { AssistantsSetting, OperatorSettingKey, OperatorSettings, Setting } from '@eigenpost/api/types'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { AdminLoadError, Page, PageHeader } from '@/sections/admin-shared'
import { MailServersCard } from '@/sections/settings-mail-servers'
import { SaveBar, SaveButton, SettingCard } from '@/sections/settings-card'
import { same, useSettingSave } from '@/sections/settings-save'
import { AnswerGroup, LeaveGuard } from '@/sections/access-rows'
import { AdminHostReach, AdminHostRecords, AdminHostsField, LeaveOutDialog } from '@/admin-hosts'
import { hostOf, hostsErrorText, leftOutHost, type HostRules } from '@/admin-host-rules'
import { useAppInfo } from '@/app-info-state'
import { useAdminLoad } from '@/use-admin'
import { useT, type TranslationKey } from '@/i18n'

type SettingsGroup = 'assistants' | 'mail' | 'adminApp'

const TITLES: Record<SettingsGroup, TranslationKey> = {
  assistants: 'admin.settings.assistants.title',
  mail: 'admin.settings.group.mail',
  adminApp: 'admin.settings.group.adminApp',
}

/** The Mail page's forms, which its one Save sends. */
const MAIL_FORMS = { webmail: 'mail-webmail' } as const

const LEADS = {
  assistants: 'admin.settings.assistants.lead',
  mail: 'admin.settings.mail.description',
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
  })
  const reportWebmail = useCallback((state: SectionState) => setMailStates((previous) => ({ ...previous, webmail: state })), [])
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

type AssistantsAnswer = 'anyone' | 'off'

/**
 * Whether assistants can connect: on for anyone who can sign in, or off. Turning them off refuses connected
 * assistants but keeps them. Who can't sign in at all is the Blocklist page's.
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
  const title = t('admin.settings.assistants.title')
  const { save, busy, error, field } = useSettingSave('assistants', title, onSaved)
  const dirty = !same(value, setting.value)
  // Turning off refuses the assistants already connected; their connections stay.
  const turningOff = setting.value.enabled && !value.enabled
  const answer: AssistantsAnswer = value.enabled ? 'anyone' : 'off'

  return (
    <form
      noValidate
      onSubmit={(event) => {
        event.preventDefault()
        if (dirty) void save(value)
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
            <SaveButton busy={busy} dirty={dirty} />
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
            { value: 'off', label: t('admin.settings.assistants.noOne'), detail: t('admin.settings.assistants.noOneDetail') },
          ]}
          onChoose={(next) => setValue({ enabled: next === 'anyone' })}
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
