import { useId } from 'react'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { useT } from '@/i18n'

/**
 * A new password typed twice, for the screens an emailed link opens. The caller compares the two
 * and passes the refusal (a mismatch, or the mail server's reason) as `error`, shown under the first.
 */
export function NewPasswordFields({
  next,
  repeat,
  error,
  disabled,
  onNextChange,
  onRepeatChange,
}: {
  next: string
  repeat: string
  error: string | null
  disabled?: boolean
  onNextChange: (value: string) => void
  onRepeatChange: (value: string) => void
}) {
  const id = useId()
  const t = useT()
  return (
    <>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${id}-next`}>{t('auth.reset.newPassword')}</Label>
        <Input
          id={`${id}-next`}
          type="password"
          autoComplete="new-password"
          required
          value={next}
          disabled={disabled}
          aria-invalid={error !== null}
          aria-describedby={error !== null ? `${id}-next-error` : undefined}
          onChange={(event) => onNextChange(event.target.value)}
        />
        {error !== null && (
          <p id={`${id}-next-error`} role="alert" className="text-sm text-destructive">
            {error}
          </p>
        )}
      </div>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${id}-repeat`}>{t('auth.reset.repeatPassword')}</Label>
        <Input
          id={`${id}-repeat`}
          type="password"
          autoComplete="new-password"
          required
          value={repeat}
          disabled={disabled}
          onChange={(event) => onRepeatChange(event.target.value)}
        />
      </div>
    </>
  )
}
