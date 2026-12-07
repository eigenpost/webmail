/**
 * One server's host, port and security, as setup and the Settings page take them. Changing the
 * security moves a port still at the usual one for the old choice to the usual one for the new.
 */
import { useId } from 'react'
import type { MailServerPart, ServerEndpoint, ServerSecurity } from '@eigenpost/api/types'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { cn } from '@eigenpost/ui/lib/utils'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@eigenpost/ui/components/select'
import { useT } from '@/i18n'
import { PART_NAME, USUAL_PORTS, useSecurityLabel } from '@/server-endpoint'

export function EndpointFields({
  part,
  legend,
  value,
  onChange,
  disabled,
  invalid,
  id: givenId,
  describedBy,
  legendHidden,
}: {
  /** Ids start with this, so a caller can move focus to `${id}-host`. */
  id?: string
  /** The text that says why the fields are marked invalid. */
  describedBy?: string
  part: MailServerPart
  /** Defaults to the server's name (IMAP, SMTP, Sieve). */
  legend?: string
  /** For screen readers only, when a heading above already names the server. */
  legendHidden?: boolean
  value: ServerEndpoint
  onChange: (value: ServerEndpoint) => void
  disabled?: boolean
  /** Which fields are wrong: both (true), or only the host or the port. */
  invalid?: boolean | 'host' | 'port'
}) {
  const t = useT()
  const ownId = useId()
  const id = givenId ?? ownId
  const hostInvalid = invalid === true || invalid === 'host'
  const portInvalid = invalid === true || invalid === 'port'
  const securityLabel = useSecurityLabel()
  const choices: Array<{ value: ServerSecurity; label: string }> = (['tls', 'starttls', 'none'] as const).map((security) => ({
    value: security,
    label: securityLabel(security),
  }))

  function setSecurity(security: ServerSecurity) {
    const usual = USUAL_PORTS[part]
    const port = value.port === usual[value.tls] ? usual[security] : value.port
    onChange({ ...value, tls: security, port })
  }

  return (
    <fieldset className="@container flex min-w-0 flex-col gap-1.5" disabled={disabled}>
      <legend className={legendHidden ? 'sr-only' : 'mb-1.5 text-sm font-medium'}>{legend ?? t(PART_NAME[part])}</legend>
      <div className="grid grid-cols-2 gap-2 @sm:grid-cols-[minmax(0,1fr)_5.5rem_8.5rem]">
        <div className="col-span-2 flex min-w-0 flex-col gap-1 @sm:col-span-1">
          <Label htmlFor={`${id}-host`} className="text-xs font-normal text-muted-foreground">
            {t('auth.credentials.host')}
          </Label>
          <Input
            id={`${id}-host`}
            required
            dir="ltr"
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
            placeholder={`${part}.example.com`}
            value={value.host}
            aria-invalid={hostInvalid || undefined}
            aria-describedby={hostInvalid ? describedBy : undefined}
            onChange={(event) => onChange({ ...value, host: event.target.value.trim() })}
          />
        </div>
        <div className="flex min-w-0 flex-col gap-1">
          <Label htmlFor={`${id}-port`} className="text-xs font-normal text-muted-foreground">
            {t('auth.credentials.port')}
          </Label>
          <Input
            id={`${id}-port`}
            required
            dir="ltr"
            // Text, not a number field: a scroll wheel or an arrow key must never change a port.
            inputMode="numeric"
            pattern="[0-9]*"
            maxLength={5}
            autoComplete="off"
            className="tabular-nums"
            value={Number.isNaN(value.port) ? '' : String(value.port)}
            aria-invalid={portInvalid || undefined}
            aria-describedby={portInvalid ? describedBy : undefined}
            onChange={(event) => {
              const digits = event.target.value.replace(/\D/g, '')
              onChange({ ...value, port: digits === '' ? Number.NaN : Number(digits) })
            }}
          />
        </div>
        <div className="flex min-w-0 flex-col gap-1">
          <Label htmlFor={`${id}-security`} className="text-xs font-normal text-muted-foreground">
            {t('auth.credentials.security')}
          </Label>
          <Select
            value={value.tls}
            items={choices}
            disabled={disabled}
            onValueChange={(next) => {
              if (next === 'tls' || next === 'starttls' || next === 'none') setSecurity(next)
            }}
          >
            <SelectTrigger id={`${id}-security`} className="w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {choices.map((choice) => (
                <SelectItem key={choice.value} value={choice.value}>
                  {choice.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
      </div>
    </fieldset>
  )
}

/**
 * `imap.example.com:993 · TLS` as text that wraps only before the dot, never inside the host or the
 * security word.
 */
export function EndpointText({ endpoint, className }: { endpoint: ServerEndpoint; className?: string }) {
  const securityLabel = useSecurityLabel()
  return (
    <code dir="ltr" className={cn('flex min-w-0 flex-wrap gap-x-1 font-mono', className)}>
      <span className="min-w-0 break-words">
        {endpoint.host}:{endpoint.port}
      </span>
      <span className="whitespace-nowrap">· {securityLabel(endpoint.tls)}</span>
    </code>
  )
}
