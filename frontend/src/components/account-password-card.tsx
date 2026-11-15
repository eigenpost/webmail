/**
 * Where an account's mail would be when its mail server no longer takes the stored
 * password (it was changed elsewhere): the new password, tried at the mail server and
 * stored when it works. The pane keeps its bar, so its line meets its neighbours' and
 * phones keep the Menu button to reach other accounts.
 */
import { useId, useState, type FormEvent, type ReactNode } from 'react'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { ApiError, updateAccountPassword } from '@/lib/api'

export interface AccountPasswordCardProps {
  accountId: string
  address: string
  /** The pane bar's title (the open folder's name). */
  title: string
  /** The phone's Menu button, as the list's own bar has it. */
  menuButton?: ReactNode
  /** The mail server took the password. */
  onUpdated: () => void
}

function errorText(err: unknown): string {
  if (err instanceof ApiError) {
    if (err.code === 'invalid_credentials') return 'Wrong password'
    if (err.code === 'imap_unavailable') return 'Mail server unreachable'
    if (err.code === 'too_many_attempts') return 'Too many tries. Try again later.'
    return err.message || 'Something went wrong'
  }
  // `fetch` got no answer: Imapio itself is down or the device is offline.
  if (err instanceof TypeError) return 'Server unreachable'
  return err instanceof Error ? err.message : 'Something went wrong'
}

export function AccountPasswordCard({ accountId, address, title, menuButton, onUpdated }: AccountPasswordCardProps) {
  const [password, setPassword] = useState('')
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const fieldId = useId()
  const errorId = useId()

  async function submit(event: FormEvent) {
    event.preventDefault()
    if (pending || password === '') return
    setPending(true)
    setError(null)
    try {
      await updateAccountPassword(accountId, password)
      onUpdated()
    } catch (err) {
      setError(errorText(err))
      setPending(false)
    }
  }

  return (
    <div className="flex h-full min-h-0 flex-col">
      <div className="flex h-pane-bar min-w-0 shrink-0 items-center gap-1 border-b px-3">
        {menuButton}
        <h2 className="min-w-0 flex-1 truncate pl-1 text-sm font-semibold">{title}</h2>
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto px-3 pt-3 pb-6">
        <Card className="mx-auto mt-[8vh] w-full max-w-sm">
          <CardHeader>
            <CardTitle className="wrap-break-word text-balance">
              The password for <span className="font-semibold">{address}</span> changed
            </CardTitle>
          </CardHeader>
          <CardContent>
            <form className="flex flex-col gap-4" onSubmit={(event) => void submit(event)} noValidate>
              <div className="flex flex-col gap-2">
                <Label htmlFor={fieldId}>Password</Label>
                <Input
                  id={fieldId}
                  type="password"
                  autoComplete="current-password"
                  value={password}
                  onChange={(event) => setPassword(event.target.value)}
                  aria-invalid={error !== null ? true : undefined}
                  aria-describedby={error !== null ? errorId : undefined}
                />
                {error !== null && (
                  <p id={errorId} role="alert" className="text-sm text-destructive">
                    {error}
                  </p>
                )}
              </div>
              <Button type="submit" className="w-full" disabled={pending || password === ''}>
                {pending ? 'Signing in…' : 'Sign in'}
              </Button>
            </form>
          </CardContent>
        </Card>
      </div>
    </div>
  )
}
