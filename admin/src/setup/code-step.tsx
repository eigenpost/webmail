/**
 * The way into setup: the one-time code from the install's output or the server log. One field takes
 * it typed or pasted whole, with or without its dashes, in any case, and shows it in its groups. A code
 * from the setup link is entered before this screen shows; it shows only when that one was refused.
 */
import { useId, useRef, useState, type FormEvent } from 'react'
import { enterSetupCode } from '@eigenpost/api'
import { Button } from '@eigenpost/ui/components/button'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Notice } from '@eigenpost/ui/components/notice'
import { SetupActions, SetupShell } from '@/setup/setup-shell'
import { codeErrorText, isSetupOver } from '@/setup/setup-errors'
import { useT } from '@/i18n'

const GROUPS = 6
const GROUP = 4
const LENGTH = GROUPS * GROUP

/** The letters and digits of what was typed, upper-cased and at most a code long. */
function codeCharacters(text: string): string {
  return text
    .toUpperCase()
    .replace(/[^A-Z0-9]/g, '')
    .slice(0, LENGTH)
}

/** `ABCDEFGH…` → `ABCD-EFGH-…`. */
function formatCode(text: string): string {
  const characters = codeCharacters(text)
  return (characters.match(new RegExp(`.{1,${GROUP}}`, 'g')) ?? []).join('-')
}

export function CodeStep({
  initialCode,
  initialError = null,
  notice,
  onEntered,
  onOver,
}: {
  initialCode: string
  /** Why the link's code was refused. */
  initialError?: string | null
  /** Why the code is asked for again. */
  notice: string | null
  onEntered: () => void
  onOver: () => void
}) {
  const t = useT()
  const id = useId()
  const [code, setCode] = useState(() => formatCode(initialCode))
  const [error, setError] = useState<string | null>(initialError)
  const [busy, setBusy] = useState(false)
  const input = useRef<HTMLInputElement>(null)
  const complete = codeCharacters(code).length === LENGTH

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!complete) {
      setError(t('admin.setup.code.incomplete'))
      input.current?.focus()
      return
    }
    setBusy(true)
    setError(null)
    try {
      await enterSetupCode(code)
      onEntered()
    } catch (err) {
      if (isSetupOver(err)) {
        onOver()
        return
      }
      setError(codeErrorText(err))
      // The button went busy and back; focus returns to the field to fix.
      input.current?.focus()
    } finally {
      setBusy(false)
    }
  }

  return (
    <SetupShell screen="code" title={t('admin.setup.title')}>
      <form className="flex flex-col gap-4" noValidate onSubmit={(event) => void handleSubmit(event)}>
        {notice !== null && error === null && <Notice tone="neutral">{notice}</Notice>}
        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${id}-code`}>{t('admin.setup.code.label')}</Label>
          <p id={`${id}-where`} className="text-xs text-muted-foreground">
            {t('admin.setup.code.where')}
          </p>
          <Input
            ref={input}
            id={`${id}-code`}
            dir="ltr"
            autoFocus
            autoComplete="one-time-code"
            autoCapitalize="characters"
            autoCorrect="off"
            spellCheck={false}
            // A code is 24 characters and 5 dashes; a pasted one may carry spaces or a line end.
            maxLength={LENGTH * 2}
            placeholder="XXXX-XXXX-XXXX-XXXX-XXXX-XXXX"
            className="h-10 text-center font-mono text-base tracking-wider placeholder:tracking-wider"
            value={code}
            aria-invalid={error !== null}
            aria-describedby={error !== null ? `${id}-error ${id}-where` : `${id}-where`}
            onChange={(event) => {
              setCode(formatCode(event.target.value))
              setError(null)
            }}
          />
          {error !== null && (
            <p id={`${id}-error`} role="alert" className="text-sm text-destructive">
              {error}
            </p>
          )}
        </div>
        <SetupActions>
          <Button type="submit" disabled={busy}>
            {busy ? t('admin.setup.checking') : t('admin.setup.continue')}
          </Button>
        </SetupActions>
      </form>
    </SetupShell>
  )
}
