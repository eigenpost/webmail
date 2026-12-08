/**
 * `AddAccountDialog` adds a mailbox. By default it sends
 * `{email, password}` and the backend finds the servers. The collapsed Advanced section
 * holds the server fields; once the incoming host is set the dialog sends the full
 * `{imap, smtp?}` shape instead, with the same password for both servers and the email
 * as the username unless one is given. The panel stays mounted while collapsed, so typed
 * values are kept and sent whether it is open or not.
 *
 * Errors stay inline (an open dialog, docs/architecture.md "Telling the user something"):
 * 422 `discovery_failed` opens Advanced; 403 `account_not_allowed`; 403 `external_account_off`
 * names the service; 422 `invalid_account` keeps the server's message; 429 `too_many_attempts` says when to try
 * again. The dialog never closes on an error.
 *
 * The password lives only in this component's state and the outgoing request body.
 *
 * Both provider buttons sit under the fields (`intent=add`), one not set up here or turned off for
 * adding disabled with the reason; an address that belongs to a provider that may be added swaps the
 * password field and Advanced for its button.
 */
import { useId, useState, type FormEvent } from 'react'
import { ChevronRightIcon } from 'lucide-react'
import { ProviderButton, ProviderButtons } from '@eigenpost/session/provider-buttons'
import { Button } from '@eigenpost/ui/components/button'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@eigenpost/ui/components/collapsible'
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@eigenpost/ui/components/dialog'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Notice } from '@eigenpost/ui/components/notice'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@eigenpost/ui/components/select'
import { useProviderMatch, useSignInProviders } from '@eigenpost/session/use-sign-in-providers'
import { startProviderFlow } from '@eigenpost/session/provider-sign-in'
import { tooManyAttemptsText } from '@eigenpost/session/sign-in-messages'
import { addAccount, addAccountByEmail, ApiError } from '@/lib/api'
import { addAccountReason, externalAccountOffText } from '@/lib/external-accounts'
import type { AccountConfigRequest, AccountListItem } from '@eigenpost/api/types'
import { t, useT } from '@/i18n'

export interface AddAccountDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  /** Called with the newly-created account on a successful add. */
  onAdded?: (account: AccountListItem) => void
}

type TlsMode = 'none' | 'starttls' | 'tls'

const TLS_MODES: readonly TlsMode[] = ['tls', 'starttls', 'none']

function tlsModeLabel(mode: TlsMode): string {
  return mode === 'tls' ? 'TLS' : mode === 'starttls' ? 'STARTTLS' : t('shell.addAccount.securityNone')
}

function isTlsMode(value: unknown): value is TlsMode {
  return typeof value === 'string' && (TLS_MODES as readonly string[]).includes(value)
}

/** Port used when the field is left empty; also its placeholder. */
const DEFAULT_PORTS: Record<'incoming' | 'outgoing', Record<TlsMode, number>> = {
  incoming: { tls: 993, starttls: 143, none: 143 },
  outgoing: { tls: 465, starttls: 587, none: 587 },
}

interface ServerFields {
  host: string
  port: string
  tlsMode: TlsMode
}

const initialFormState = {
  email: '',
  password: '',
  incoming: { host: '', port: '', tlsMode: 'tls' } as ServerFields,
  outgoing: { host: '', port: '', tlsMode: 'tls' } as ServerFields,
  username: '',
}

type FormState = typeof initialFormState

function serverConfig(
  fields: ServerFields,
  kind: 'incoming' | 'outgoing',
  username: string,
  secret: string,
): AccountConfigRequest['imap'] {
  const port = fields.port.trim()
  return {
    host: fields.host.trim(),
    port: port === '' ? DEFAULT_PORTS[kind][fields.tlsMode] : Number(port),
    tlsMode: fields.tlsMode,
    username,
    secret,
  }
}

/** The full shape when the incoming host is set, otherwise null (send by address). */
function fullConfig(form: FormState): AccountConfigRequest | null {
  if (form.incoming.host.trim() === '') return null
  const username = form.username.trim() || form.email.trim()
  return {
    imap: serverConfig(form.incoming, 'incoming', username, form.password),
    smtp:
      form.outgoing.host.trim() === ''
        ? null
        : serverConfig(form.outgoing, 'outgoing', username, form.password),
  }
}

function addErrorText(err: unknown): string {
  if (err instanceof ApiError) {
    switch (err.code) {
      case 'discovery_failed':
        return t('shell.addAccount.discoveryFailed')
      case 'too_many_attempts':
        return tooManyAttemptsText(err.retryAfterSeconds)
      case 'account_not_allowed':
        return t('shell.addAccount.notAllowed')
      case 'external_account_off':
        return externalAccountOffText(err.service)
      case 'invalid_account':
        return err.message || t('shell.addAccount.invalid')
      case 'imap_unavailable':
        return t('shell.addAccount.serverUnreachable')
    }
  }
  return t('shell.addAccount.failed')
}

function ServerFieldset({
  id,
  legend,
  kind,
  value,
  onChange,
  hostRequired,
  disabled,
}: {
  id: string
  legend: string
  kind: 'incoming' | 'outgoing'
  value: ServerFields
  onChange: (next: ServerFields) => void
  hostRequired: boolean
  disabled: boolean
}) {
  const t = useT()
  return (
    <fieldset className="flex flex-col gap-3">
      <legend className="mb-3 text-sm font-medium">{legend}</legend>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${id}-host`}>{t('shell.addAccount.host')}</Label>
        <Input
          id={`${id}-host`}
          required={hostRequired}
          value={value.host}
          onChange={(event) => onChange({ ...value, host: event.target.value })}
          disabled={disabled}
          autoComplete="off"
          spellCheck={false}
        />
      </div>
      <div className="grid grid-cols-2 gap-3">
        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${id}-port`}>{t('shell.addAccount.port')}</Label>
          <Input
            id={`${id}-port`}
            type="number"
            inputMode="numeric"
            min={1}
            max={65535}
            placeholder={String(DEFAULT_PORTS[kind][value.tlsMode])}
            value={value.port}
            onChange={(event) => onChange({ ...value, port: event.target.value })}
            disabled={disabled}
          />
        </div>
        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${id}-security`}>{t('shell.addAccount.security')}</Label>
          <Select
            value={value.tlsMode}
            onValueChange={(next) => {
              if (isTlsMode(next)) onChange({ ...value, tlsMode: next })
            }}
            disabled={disabled}
          >
            <SelectTrigger id={`${id}-security`} className="w-full">
              <SelectValue>{(v: TlsMode) => tlsModeLabel(v)}</SelectValue>
            </SelectTrigger>
            <SelectContent>
              {TLS_MODES.map((mode) => (
                <SelectItem key={mode} value={mode}>
                  {tlsModeLabel(mode)}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
      </div>
    </fieldset>
  )
}

export function AddAccountDialog({ open, onOpenChange, onAdded }: AddAccountDialogProps) {
  const t = useT()
  const [form, setForm] = useState(initialFormState)
  const [advancedOpen, setAdvancedOpen] = useState(false)
  const [submitting, setSubmitting] = useState(false)
  const [errorMessage, setErrorMessage] = useState<string | null>(null)
  const formId = useId()
  const options = useSignInProviders(open)
  // Only a provider that may be added takes over; one that can't leaves the password, its button disabled.
  const match = useProviderMatch(form.email, options?.providers ?? null)
  const matched = match !== null && options !== null && addAccountReason(match.provider, options) === undefined ? match.provider : null

  // Any advanced field filled means the incoming host is needed to send the full shape.
  const advancedTouched =
    form.incoming.host.trim() !== '' ||
    form.incoming.port.trim() !== '' ||
    form.outgoing.host.trim() !== '' ||
    form.outgoing.port.trim() !== '' ||
    form.username.trim() !== ''

  function handleOpenChange(nextOpen: boolean) {
    if (!nextOpen) {
      setForm(initialFormState)
      setAdvancedOpen(false)
      setErrorMessage(null)
    }
    onOpenChange(nextOpen)
  }

  // A required Advanced field can block submit while the panel is collapsed; open it
  // and re-run validation so the browser points at the field.
  function handleInvalid(event: FormEvent<HTMLFormElement>) {
    if (advancedOpen) return
    const formElement = event.currentTarget
    setAdvancedOpen(true)
    requestAnimationFrame(() => formElement.reportValidity())
  }

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (matched !== null) {
      startProviderFlow(matched, { intent: 'add', email: form.email })
      return
    }
    setErrorMessage(null)
    setSubmitting(true)

    const cfg = fullConfig(form)
    try {
      const account = cfg
        ? await addAccount(cfg)
        : await addAccountByEmail({ email: form.email.trim(), password: form.password })
      onAdded?.(account)
      handleOpenChange(false)
    } catch (err) {
      if (err instanceof ApiError && err.code === 'discovery_failed') {
        setAdvancedOpen(true)
      }
      setErrorMessage(addErrorText(err))
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <Dialog open={open} onOpenChange={handleOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t('shell.addAccount.title')}</DialogTitle>
        </DialogHeader>

        <form
          id={formId}
          className="-mx-4 flex max-h-[65vh] flex-col gap-3 overflow-y-auto px-4 py-1"
          onSubmit={handleSubmit}
          onInvalidCapture={handleInvalid}
        >
          {errorMessage && <Notice tone="danger">{errorMessage}</Notice>}

          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${formId}-email`}>{t('shell.addAccount.email')}</Label>
            <Input
              id={`${formId}-email`}
              type="email"
              required
              value={form.email}
              onChange={(event) => setForm((prev) => ({ ...prev, email: event.target.value }))}
              disabled={submitting}
              autoComplete="off"
              spellCheck={false}
            />
          </div>
          {matched !== null ? (
            <ProviderButton provider={matched} intent="add" email={form.email} variant="default" className="w-full" />
          ) : (
            <>
              <div className="flex flex-col gap-1.5">
                <Label htmlFor={`${formId}-password`}>{t('shell.addAccount.password')}</Label>
                <Input
                  id={`${formId}-password`}
                  type="password"
                  required
                  value={form.password}
                  onChange={(event) => setForm((prev) => ({ ...prev, password: event.target.value }))}
                  disabled={submitting}
                  autoComplete="new-password"
                />
              </div>

              <Collapsible open={advancedOpen} onOpenChange={setAdvancedOpen}>
                <CollapsibleTrigger
                  render={
                    <Button
                      type="button"
                      variant="ghost"
                      size="sm"
                      className="-ms-2 self-start text-muted-foreground [&[data-panel-open]>svg]:rotate-90 rtl:[&[data-panel-open]>svg]:-rotate-90"
                    />
                  }
                >
                  <ChevronRightIcon className="transition-transform duration-(--motion-fast) ease-motion rtl:-scale-x-100" />
                  {t('shell.addAccount.advanced')}
                </CollapsibleTrigger>
                <CollapsibleContent keepMounted className="flex flex-col gap-5 pt-3">
                  <ServerFieldset
                    id={`${formId}-incoming`}
                    legend={t('shell.addAccount.incoming')}
                    kind="incoming"
                    value={form.incoming}
                    onChange={(incoming) => setForm((prev) => ({ ...prev, incoming }))}
                    hostRequired={advancedTouched}
                    disabled={submitting}
                  />
                  <ServerFieldset
                    id={`${formId}-outgoing`}
                    legend={t('shell.addAccount.outgoing')}
                    kind="outgoing"
                    value={form.outgoing}
                    onChange={(outgoing) => setForm((prev) => ({ ...prev, outgoing }))}
                    hostRequired={false}
                    disabled={submitting}
                  />
                  <div className="flex flex-col gap-1.5">
                    <Label htmlFor={`${formId}-username`}>{t('shell.addAccount.username')}</Label>
                    <Input
                      id={`${formId}-username`}
                      placeholder={form.email.trim() || undefined}
                      value={form.username}
                      onChange={(event) => setForm((prev) => ({ ...prev, username: event.target.value }))}
                      disabled={submitting}
                      autoComplete="off"
                      spellCheck={false}
                    />
                  </div>
                </CollapsibleContent>
              </Collapsible>
              <ProviderButtons
                reasonFor={options === null ? null : (provider) => addAccountReason(provider, options)}
                intent="add"
                email={form.email}
                disabled={submitting}
              />
            </>
          )}
        </form>

        <DialogFooter>
          <Button type="button" variant="outline" onClick={() => handleOpenChange(false)} disabled={submitting}>
            {t('common.cancel')}
          </Button>
          {matched === null && (
            <Button type="submit" form={formId} disabled={submitting}>
              {submitting ? t('shell.addAccount.adding') : t('shell.addAccount.add')}
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
