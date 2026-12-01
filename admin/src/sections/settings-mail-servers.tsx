/**
 * The mail servers card of Settings: the default servers and any per domain, each a line with Edit and
 * a menu holding Remove. Beside the mail server Imapio installed, these are for the domains it doesn't
 * serve, and the card says so. A server is edited in a dialog: Test first, which names the one that
 * doesn't answer and keeps saying so until a test passes; Save there applies the change at once. Find
 * fills the fields from a domain, found as setup finds a server and already tested.
 */
import { useId, useState, type FormEvent } from 'react'
import { PlusIcon } from 'lucide-react'
import { ApiError, findMailServer, putSetting, testMailServer } from '@imapio/api'
import type { MailServer, MailServerPart, MailServersSetting, ServerEndpoint, Setting } from '@imapio/api/types'
import { Button } from '@imapio/ui/components/button'
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@imapio/ui/components/dialog'
import { Input } from '@imapio/ui/components/input'
import { Label } from '@imapio/ui/components/label'
import { Notice } from '@imapio/ui/components/notice'
import { Switch } from '@imapio/ui/components/switch'
import { useNotify } from '@imapio/ui/lib/notify'
import { CancelButton, ConfirmDialog } from '@/sections/admin-shared'
import { RowMenu, UnavailableItem } from '@/data-table'
import { DropdownMenuItem } from '@imapio/ui/components/dropdown-menu'
import { useBundled } from '@/app-info-state'
import { SettingCard } from '@/sections/settings-card'
import { EndpointFields } from '@/server-fields'
import { PART_NAME, emptyEndpoint, emptyServer, endpointComplete, endpointText, useSecurityLabel } from '@/server-endpoint'
import { isHostName } from '@/patterns'
import { adminErrorText } from '@/use-admin'
import { useT } from '@/i18n'

/** What's being edited: the default servers, one domain's, or a new domain's. */
type Editing = { kind: 'default' } | { kind: 'domain'; domain: string } | { kind: 'new' }

export function MailServersCard({
  setting,
  onSaved,
  onReset,
}: {
  setting: Setting<MailServersSetting>
  onSaved: (setting: Setting<MailServersSetting>) => void
  onReset: () => Promise<void>
}) {
  const t = useT()
  const id = useId()
  const notify = useNotify()
  const securityLabel = useSecurityLabel()
  const value: MailServersSetting = { default: setting.value.default ?? null, domains: setting.value.domains ?? [] }
  const [editing, setEditing] = useState<Editing | null>(null)
  const [removing, setRemoving] = useState<{ kind: 'default' } | { kind: 'domain'; domain: string } | null>(null)
  const bundled = useBundled()
  const title = bundled === true ? t('admin.settings.mailServers.otherTitle') : t('admin.settings.mailServers.title')

  async function store(next: MailServersSetting) {
    const startedAt = Date.now()
    const saved = await putSetting('mailServers', next)
    notify({ tone: 'success', text: t('admin.settings.saved', { setting: title }), startedAt })
    onSaved(saved)
  }

  const rows: Array<{ key: string; label: string; server: MailServer | null; edit: Editing; remove: { kind: 'default' } | { kind: 'domain'; domain: string } }> = [
    { key: '*', label: t('admin.settings.mailServers.default'), server: value.default, edit: { kind: 'default' }, remove: { kind: 'default' } },
    ...value.domains.map((entry) => ({
      key: entry.domain,
      label: entry.domain,
      server: entry.server,
      edit: { kind: 'domain', domain: entry.domain } as const,
      remove: { kind: 'domain', domain: entry.domain } as const,
    })),
  ]

  const editedServer =
    editing === null || editing.kind === 'new'
      ? null
      : editing.kind === 'default'
        ? value.default
        : (value.domains.find((entry) => entry.domain === editing.domain)?.server ?? null)

  return (
    <>
      <SettingCard
        id={id}
        title={title}
        source={setting.source}
        fileSet={setting.fileSet}
        unset={value.default === null && value.domains.length === 0}
        error={null}
        onReset={onReset}
        footer={
          <Button type="button" variant="outline" onClick={() => setEditing({ kind: 'new' })}>
            <PlusIcon data-icon="inline-start" />
            {t('admin.settings.mailServers.addDomain')}
          </Button>
        }
      >
        <ul className="flex flex-col divide-y rounded-lg border">
          {rows.map((row) => (
            <li
              key={row.key}
              className="grid min-w-0 grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 gap-y-0.5 px-3 py-2 @xl:grid-cols-[10rem_minmax(0,1fr)_auto]"
            >
              <span dir={row.key === '*' ? undefined : 'ltr'} className="min-w-0 truncate text-sm font-medium" title={row.label}>
                {row.label}
              </span>
              {/* On a narrow page the servers go under the name, the full width. */}
              <span className="col-span-2 row-start-2 flex min-w-0 flex-col text-xs text-muted-foreground @xl:col-span-1 @xl:col-start-2 @xl:row-start-1">
                {row.server === null ? (
                  <span>{t('admin.settings.mailServers.none')}</span>
                ) : (
                  <>
                    <code dir="ltr" className="truncate font-mono" title={endpointText(row.server.imap, securityLabel)}>
                      {t(PART_NAME.imap)} {endpointText(row.server.imap, securityLabel)}
                    </code>
                    <code dir="ltr" className="truncate font-mono" title={endpointText(row.server.smtp, securityLabel)}>
                      {t(PART_NAME.smtp)} {endpointText(row.server.smtp, securityLabel)}
                    </code>
                  </>
                )}
              </span>
              <span className="col-start-2 row-start-1 flex shrink-0 items-center gap-1 @xl:col-start-3">
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  aria-label={
                    row.server === null
                      ? t('admin.settings.mailServers.setFor', { name: row.label })
                      : t('admin.settings.mailServers.editFor', { name: row.label })
                  }
                  onClick={() => setEditing(row.edit)}
                >
                  {row.server === null ? t('admin.settings.mailServers.set') : t('admin.settings.mailServers.edit')}
                </Button>
                <RowMenu label={t('admin.actionsFor', { name: row.label })}>
                  {row.server === null ? (
                    <UnavailableItem reason={t('admin.settings.mailServers.none')}>{t('admin.removeEllipsis')}</UnavailableItem>
                  ) : (
                    <DropdownMenuItem variant="destructive" onClick={() => setRemoving(row.remove)}>
                      {t('admin.removeEllipsis')}
                    </DropdownMenuItem>
                  )}
                </RowMenu>
              </span>
            </li>
          ))}
        </ul>
      </SettingCard>

      <ServerDialog
        key={editing === null ? 'closed' : JSON.stringify(editing)}
        editing={editing}
        server={editedServer}
        takenDomains={value.domains.map((entry) => entry.domain)}
        onClose={() => setEditing(null)}
        onSave={async (domain, server) => {
          if (editing === null) return
          if (editing.kind === 'default') await store({ ...value, default: server })
          else if (editing.kind === 'domain') {
            await store({ ...value, domains: value.domains.map((entry) => (entry.domain === editing.domain ? { domain, server } : entry)) })
          } else await store({ ...value, domains: [...value.domains, { domain, server }] })
        }}
      />

      <ConfirmDialog
        open={removing !== null}
        title={
          removing?.kind === 'domain'
            ? t('admin.settings.mailServers.removeDomainTitle', { domain: removing.domain })
            : t('admin.settings.mailServers.removeDefaultTitle')
        }
        confirm={t('admin.remove')}
        failed="admin.settings.saveFailed"
        onConfirm={async () => {
          if (removing === null) return
          if (removing.kind === 'default') await store({ ...value, default: null })
          else await store({ ...value, domains: value.domains.filter((entry) => entry.domain !== removing.domain) })
        }}
        onClose={() => setRemoving(null)}
      />
    </>
  )
}

function ServerDialog({
  editing,
  server,
  takenDomains,
  onClose,
  onSave,
}: {
  editing: Editing | null
  server: MailServer | null
  takenDomains: string[]
  onClose: () => void
  onSave: (domain: string, server: MailServer) => Promise<void>
}) {
  const t = useT()
  const id = useId()
  const start = server ?? emptyServer()
  const [domain, setDomain] = useState(editing?.kind === 'domain' ? editing.domain : '')
  const [imap, setImap] = useState<ServerEndpoint>(start.imap)
  const [smtp, setSmtp] = useState<ServerEndpoint>(start.smtp)
  const [sieve, setSieve] = useState<ServerEndpoint | null>(start.sieve)
  const [domainError, setDomainError] = useState<string | null>(null)
  const [test, setTest] = useState<{ ok: true } | { ok: false; which: MailServerPart | null } | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState<'test' | 'save' | 'find' | null>(null)
  // The default servers have no domain of their own: the one to find them by is typed apart.
  const [findDomain, setFindDomain] = useState('')
  const [findError, setFindError] = useState<string | null>(null)

  const forDomain = editing?.kind === 'domain' || editing?.kind === 'new'
  const current: MailServer = { imap, smtp, sieve }
  const complete = endpointComplete(imap) && endpointComplete(smtp) && (sieve === null || endpointComplete(sieve))

  /** A change makes a passed test stale; a failed one stays until a test passes. */
  function changed() {
    setTest((previous) => (previous?.ok === true ? null : previous))
    setError(null)
  }

  async function runTest() {
    setError(null)
    setBusy('test')
    try {
      const result = await testMailServer(current)
      setTest(result.ok ? { ok: true } : { ok: false, which: result.which })
    } catch (err) {
      setError(adminErrorText(err, 'admin.settings.mailServers.testFailed'))
    } finally {
      setBusy(null)
    }
  }

  async function runFind() {
    const typed = (forDomain ? domain : findDomain).trim().toLowerCase()
    if (!isHostName(typed)) {
      setFindError(t('admin.patterns.invalidHost'))
      return
    }
    setFindError(null)
    setError(null)
    setBusy('find')
    try {
      const found = await findMailServer(typed)
      setImap(found.imap)
      setSmtp(found.smtp)
      setSieve(found.sieve)
      // The server tests what it finds before answering.
      setTest({ ok: true })
    } catch (err) {
      if (err instanceof ApiError && err.status === 404) setFindError(t('admin.settings.mailServers.notFound'))
      else if (err instanceof ApiError && err.code === 'mail_server_unreachable' && err.which !== undefined) {
        setFindError(t('admin.setup.server.unreachable', { server: t(PART_NAME[err.which]) }))
      } else setFindError(adminErrorText(err, 'admin.settings.mailServers.findFailed'))
    } finally {
      setBusy(null)
    }
  }

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const typed = domain.trim().toLowerCase()
    if (forDomain) {
      if (!isHostName(typed)) {
        setDomainError(t('admin.patterns.invalidHost'))
        return
      }
      if (editing?.kind === 'new' && takenDomains.includes(typed)) {
        setDomainError(t('admin.settings.mailServers.domainTaken'))
        return
      }
    }
    if (!complete) return
    setBusy('save')
    setError(null)
    try {
      await onSave(typed, current)
      onClose()
    } catch (err) {
      setError(adminErrorText(err, 'admin.settings.saveFailed'))
    } finally {
      setBusy(null)
    }
  }

  const title =
    editing?.kind === 'default'
      ? t('admin.settings.mailServers.defaultTitle')
      : editing?.kind === 'domain'
        ? editing.domain
        : t('admin.settings.mailServers.addDomain')

  const failedPart = test !== null && !test.ok ? test.which : null
  const passed = test?.ok === true

  return (
    <Dialog
      open={editing !== null}
      onOpenChange={(open) => {
        if (!open && busy === null) onClose()
      }}
    >
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle className="break-all">{title}</DialogTitle>
        </DialogHeader>
        <form id={`${id}-form`} noValidate className="flex max-h-[65dvh] flex-col gap-4 overflow-y-auto px-0.5" onSubmit={(event) => void handleSubmit(event)}>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${id}-domain`}>{t('admin.domain')}</Label>
            <div className="flex gap-2">
              <Input
                id={`${id}-domain`}
                dir="ltr"
                autoFocus={forDomain}
                autoComplete="off"
                autoCapitalize="none"
                spellCheck={false}
                value={forDomain ? domain : findDomain}
                aria-invalid={domainError !== null || findError !== null}
                aria-describedby={domainError !== null || findError !== null ? `${id}-domain-error` : undefined}
                onChange={(event) => {
                  if (forDomain) setDomain(event.target.value)
                  else setFindDomain(event.target.value)
                  setDomainError(null)
                  setFindError(null)
                }}
                onKeyDown={(event) => {
                  // Enter in the default servers' domain finds them; it isn't saved with them.
                  if (!forDomain && event.key === 'Enter') {
                    event.preventDefault()
                    void runFind()
                  }
                }}
              />
              <Button
                type="button"
                variant="outline"
                disabled={busy !== null || (forDomain ? domain : findDomain).trim() === ''}
                onClick={() => void runFind()}
              >
                {busy === 'find' ? t('admin.settings.mailServers.finding') : t('admin.settings.mailServers.find')}
              </Button>
            </div>
            {(domainError ?? findError) !== null && (
              <p id={`${id}-domain-error`} role="alert" className="text-sm text-destructive">
                {domainError ?? findError}
              </p>
            )}
          </div>
          <EndpointFields
            part="imap"
            value={imap}
            invalid={failedPart === 'imap'}
            describedBy={`${id}-test-failed`}
            onChange={(next) => {
              setImap(next)
              changed()
            }}
          />
          <EndpointFields
            part="smtp"
            value={smtp}
            invalid={failedPart === 'smtp'}
            describedBy={`${id}-test-failed`}
            onChange={(next) => {
              setSmtp(next)
              changed()
            }}
          />
          <div className="flex items-center gap-3">
            <Switch
              id={`${id}-sieve`}
              checked={sieve !== null}
              onCheckedChange={(on: boolean) => {
                setSieve(on ? emptyEndpoint('sieve') : null)
                changed()
              }}
            />
            <Label htmlFor={`${id}-sieve`}>{t(PART_NAME.sieve)}</Label>
          </div>
          {sieve !== null && (
            <EndpointFields
              part="sieve"
              value={sieve}
              invalid={failedPart === 'sieve'}
              describedBy={`${id}-test-failed`}
              onChange={(next) => {
                setSieve(next)
                changed()
              }}
            />
          )}
          {test?.ok === true && (
            <p role="status" className="text-sm text-success">
              {t('admin.settings.mailServers.works')}
            </p>
          )}
          {test !== null && !test.ok && (
            <Notice tone="danger" id={`${id}-test-failed`}>
              {test.which === null
                ? t('admin.settings.mailServers.testFailed')
                : t('admin.setup.server.unreachable', { server: t(PART_NAME[test.which]) })}
            </Notice>
          )}
          {error !== null && <Notice tone="danger">{error}</Notice>}
        </form>
        <DialogFooter>
          <CancelButton disabled={busy !== null} />
          {/* Test comes first and leads until it passes; then Save does. */}
          <Button type="button" variant={passed ? 'outline' : 'default'} disabled={busy !== null || !complete} onClick={() => void runTest()}>
            {busy === 'test' ? t('admin.providers.testing') : t('admin.providers.test')}
          </Button>
          <Button type="submit" form={`${id}-form`} variant={passed ? 'default' : 'outline'} disabled={busy !== null || !complete}>
            {busy === 'save' ? t('admin.saving') : t('admin.save')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
