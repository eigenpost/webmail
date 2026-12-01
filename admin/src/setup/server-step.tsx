/**
 * Which mail server Imapio works with. The one Imapio installed is found on its own and taken with
 * one click. Otherwise an existing server, found from its mail domain as the webmail finds servers,
 * or by its IMAP and SMTP addresses; either way it is reached before setup goes on, and the one that
 * can't be reached is named.
 */
import { useId, useState, type FormEvent } from 'react'
import { CircleCheckIcon, ServerIcon } from 'lucide-react'
import { ApiError, setupServer } from '@imapio/api'
import type { MailServerPart, SetupServerRequest, SetupServerResult, ServerEndpoint } from '@imapio/api/types'
import { Button } from '@imapio/ui/components/button'
import { Input } from '@imapio/ui/components/input'
import { Label } from '@imapio/ui/components/label'
import { Notice } from '@imapio/ui/components/notice'
import { Segmented, StatusBadge } from '@/sections/admin-shared'
import { EndpointFields } from '@/server-fields'
import { PART_NAME, emptyEndpoint, endpointComplete, endpointText, useSecurityLabel } from '@/server-endpoint'
import { isHostName } from '@/patterns'
import { SetupActions, SetupShell } from '@/setup/setup-shell'
import { isSetupOver, needsCode, setupErrorText } from '@/setup/setup-errors'
import { useT } from '@/i18n'

type Mode = 'domain' | 'addresses'

interface Failure {
  text: string
  which: MailServerPart | null
}

export function ServerStep({
  bundled,
  onDone,
  onCodeNeeded,
  onOver,
}: {
  bundled: boolean
  onDone: () => void
  onCodeNeeded: () => void
  onOver: () => void
}) {
  const t = useT()
  const [busy, setBusy] = useState(false)
  const [failure, setFailure] = useState<Failure | null>(null)
  const [found, setFound] = useState<SetupServerResult | null>(null)

  /** Sends the choice; true when the server was reached. */
  async function choose(request: SetupServerRequest): Promise<boolean> {
    setBusy(true)
    setFailure(null)
    setFound(null)
    try {
      setFound(await setupServer(request))
      return true
    } catch (err) {
      if (isSetupOver(err)) onOver()
      else if (needsCode(err)) onCodeNeeded()
      else if (err instanceof ApiError && err.code === 'mail_server_unreachable') {
        const which = err.which === 'smtp' || err.which === 'sieve' ? err.which : 'imap'
        setFailure({ text: t('admin.setup.server.unreachable', { server: t(PART_NAME[which]) }), which })
      } else setFailure({ text: setupErrorText(err, 'admin.setup.server.failed'), which: null })
      return false
    } finally {
      setBusy(false)
    }
  }

  if (bundled) {
    return (
      <SetupShell screen="server" title={t('admin.setup.server.title')}>
        <div className="flex flex-col gap-4">
          <div className="flex items-center gap-3 rounded-lg border px-3 py-3">
            <ServerIcon aria-hidden="true" className="size-4 shrink-0 text-muted-foreground" />
            <span className="min-w-0 flex-1 text-sm font-medium">{t('admin.setup.server.bundled')}</span>
            <StatusBadge tone="good">{t('admin.setup.server.found')}</StatusBadge>
          </div>
          {failure !== null && (
            <Notice
              tone="danger"
              action={
                <Button type="button" variant="outline" size="sm" disabled={busy} onClick={() => void choose({ kind: 'bundled' }).then((ok) => ok && onDone())}>
                  {t('admin.setup.tryAgain')}
                </Button>
              }
            >
              {failure.text}
            </Notice>
          )}
          <SetupActions>
            <Button type="button" disabled={busy} onClick={() => void choose({ kind: 'bundled' }).then((ok) => ok && onDone())}>
              {busy ? t('admin.setup.checking') : t('admin.setup.server.useThis')}
            </Button>
          </SetupActions>
        </div>
      </SetupShell>
    )
  }

  return <ExistingServer busy={busy} failure={failure} found={found} onChoose={choose} onClear={() => setFound(null)} onDone={onDone} />
}

function ExistingServer({
  busy,
  failure,
  found,
  onChoose,
  onClear,
  onDone,
}: {
  busy: boolean
  failure: Failure | null
  found: SetupServerResult | null
  onChoose: (request: SetupServerRequest) => Promise<boolean>
  onClear: () => void
  onDone: () => void
}) {
  const t = useT()
  const id = useId()
  const [mode, setMode] = useState<Mode>('domain')
  const [domain, setDomain] = useState('')
  const [domainError, setDomainError] = useState<string | null>(null)
  const [imap, setImap] = useState<ServerEndpoint>(() => emptyEndpoint('imap'))
  const [smtp, setSmtp] = useState<ServerEndpoint>(() => emptyEndpoint('smtp'))

  const request: SetupServerRequest = mode === 'domain' ? { kind: 'existing', domain: domain.trim().toLowerCase() } : { kind: 'existing', imap, smtp }

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (found !== null) {
      onDone()
      return
    }
    if (mode === 'domain' && !isHostName(domain.trim().toLowerCase())) {
      setDomainError(t('admin.setup.server.domainInvalid'))
      return
    }
    void onChoose(request)
  }

  const ready = mode === 'domain' ? domain.trim() !== '' : endpointComplete(imap) && endpointComplete(smtp)

  return (
    <SetupShell screen="server" title={t('admin.setup.server.title')}>
      <form className="flex flex-col gap-4" noValidate onSubmit={submit}>
        <Segmented
          label={t('admin.setup.server.findBy')}
          value={mode}
          options={[
            { value: 'domain', label: t('admin.setup.server.byDomain') },
            { value: 'addresses', label: t('admin.setup.server.byAddress') },
          ]}
          onChange={(next) => {
            setMode(next)
            onClear()
          }}
        />

        {mode === 'domain' ? (
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${id}-domain`}>{t('admin.setup.server.domain')}</Label>
            <Input
              id={`${id}-domain`}
              dir="ltr"
              autoFocus
              autoComplete="off"
              autoCapitalize="none"
              spellCheck={false}
              placeholder="example.com"
              value={domain}
              aria-invalid={domainError !== null}
              aria-describedby={domainError !== null ? `${id}-domain-error` : undefined}
              onChange={(event) => {
                setDomain(event.target.value)
                setDomainError(null)
                onClear()
              }}
            />
            {domainError !== null && (
              <p id={`${id}-domain-error`} role="alert" className="text-sm text-destructive">
                {domainError}
              </p>
            )}
          </div>
        ) : (
          <>
            <EndpointFields
              part="imap"
              value={imap}
              invalid={failure?.which === 'imap'}
              onChange={(next) => {
                setImap(next)
                onClear()
              }}
            />
            <EndpointFields
              part="smtp"
              value={smtp}
              invalid={failure?.which === 'smtp'}
              onChange={(next) => {
                setSmtp(next)
                onClear()
              }}
            />
          </>
        )}

        {failure !== null && (
          <Notice
            tone="danger"
            action={
              <Button type="button" variant="outline" size="sm" disabled={busy || !ready} onClick={() => void onChoose(request)}>
                {t('admin.setup.tryAgain')}
              </Button>
            }
          >
            {failure.text}
          </Notice>
        )}

        {found !== null && <FoundServer found={found} />}

        <SetupActions>
          {found === null ? (
            <Button type="submit" disabled={busy || !ready}>
              {busy ? t('admin.setup.checking') : mode === 'domain' ? t('admin.setup.server.find') : t('admin.setup.server.test')}
            </Button>
          ) : (
            <Button type="submit">{t('admin.setup.continue')}</Button>
          )}
        </SetupActions>
      </form>
    </SetupShell>
  )
}

/** The servers reached, each on its line. */
function FoundServer({ found }: { found: SetupServerResult }) {
  const t = useT()
  const securityLabel = useSecurityLabel()
  const rows: Array<{ part: MailServerPart; endpoint: ServerEndpoint | null }> = [
    { part: 'imap', endpoint: found.imap },
    { part: 'smtp', endpoint: found.smtp },
    { part: 'sieve', endpoint: found.sieve },
  ]
  return (
    <ul role="status" aria-label={t('admin.setup.server.reached')} className="flex flex-col divide-y rounded-lg border text-sm">
      {rows.map(({ part, endpoint }) => (
        <li key={part} className="flex min-w-0 items-center gap-3 px-3 py-2">
          <span className="w-12 shrink-0 font-medium">{t(PART_NAME[part])}</span>
          {endpoint === null ? (
            <span className="min-w-0 flex-1 text-muted-foreground">{t('admin.setup.server.none')}</span>
          ) : (
            <>
              <code dir="ltr" className="min-w-0 flex-1 font-mono text-xs break-all">
                {endpointText(endpoint, securityLabel)}
              </code>
              <CircleCheckIcon aria-label={t('admin.setup.server.reached')} className="size-4 shrink-0 text-success" />
            </>
          )}
        </li>
      ))}
    </ul>
  )
}
