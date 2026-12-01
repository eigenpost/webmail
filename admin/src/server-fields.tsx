/**
 * One server's host, port and security, as setup and the Settings page take them. Changing the
 * security moves a port still at the usual one for the old choice to the usual one for the new.
 */
import { useId } from 'react'
import type { MailServerPart, ServerEndpoint, ServerSecurity } from '@imapio/api/types'
import { Input } from '@imapio/ui/components/input'
import { Label } from '@imapio/ui/components/label'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@imapio/ui/components/select'
import { useT } from '@/i18n'
import { PART_NAME, USUAL_PORTS, useSecurityLabel } from '@/server-endpoint'

export function EndpointFields({
  part,
  legend,
  value,
  onChange,
  disabled,
  invalid,
}: {
  part: MailServerPart
  /** Defaults to the server's name (IMAP, SMTP, Sieve). */
  legend?: string
  value: ServerEndpoint
  onChange: (value: ServerEndpoint) => void
  disabled?: boolean
  /** The server didn't answer: the fields show it. */
  invalid?: boolean
}) {
  const t = useT()
  const id = useId()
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
      <legend className="mb-1.5 text-sm font-medium">{legend ?? t(PART_NAME[part])}</legend>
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
            aria-invalid={invalid || undefined}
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
            type="number"
            inputMode="numeric"
            min={1}
            max={65535}
            className="tabular-nums"
            value={Number.isNaN(value.port) ? '' : String(value.port)}
            aria-invalid={invalid || undefined}
            onChange={(event) => onChange({ ...value, port: event.target.value === '' ? Number.NaN : Number(event.target.value) })}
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
