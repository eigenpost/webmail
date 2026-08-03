/**
 * `AccountRecoverySection` is the Recovery section of `/settings` (`settings-view.tsx`)
 * — administrator-only (FR-019–FR-021), rendered conditionally by that page based on
 * `session.isAdministrator` rather than behind a dedicated route/guard, since it's now
 * one section of the single settings page rather than its own destination (the former
 * `/admin` route and rail icon, both named "Admin recovery," are gone — this section
 * isn't named after "admin" or "restore" for the same reason the page it lives on
 * isn't: it's what a person with the authority to help does when a colleague is locked
 * out, not a special "admin mode"). Real enforcement remains server-side (the backend's
 * own `administrator_required` check on every request here); the conditional render is
 * UX, not security.
 *
 * "Locate a specific person" (FR-020): the only recovery endpoint this feature's
 * contract defines (`POST /api/v1/admin/users/{userID}/2fa/disable`) takes a `userID`
 * path parameter directly — there is no search-by-name/email endpoint in this feature's
 * contract (contracts/auth-api.md, contracts/frontend-api.md's Admin section).
 * "Locating" a locked-out person is therefore, in practice, entering (or pasting, e.g.
 * from a support ticket) that person's known `userID` here before disabling their
 * two-factor authentication.
 *
 * Below the disable-2FA action, a reviewable audit history (FR-021) lists every
 * recovery action recorded so far, via `use-recovery-actions.ts`.
 */
import { useId, useState, type FormEvent } from 'react'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Skeleton } from '@/components/ui/skeleton'
import { useRecoveryActions } from '@/hooks/use-recovery-actions'
import { adminDisableTwoFactor, ApiError } from '@/lib/api'

export function AccountRecoverySection() {
  const [userId, setUserId] = useState('')
  const [busy, setBusy] = useState(false)
  const [errorMessage, setErrorMessage] = useState<string | null>(null)
  const [successMessage, setSuccessMessage] = useState<string | null>(null)
  const formId = useId()

  const { data: actions, error: actionsError, loading: actionsLoading, refetch } = useRecoveryActions()

  async function handleDisable(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setErrorMessage(null)
    setSuccessMessage(null)
    const trimmedUserId = userId.trim()
    if (!trimmedUserId) return

    setBusy(true)
    try {
      await adminDisableTwoFactor(trimmedUserId)
      setSuccessMessage(`Two-factor authentication disabled for ${trimmedUserId}.`)
      setUserId('')
      refetch()
    } catch (err) {
      if (err instanceof ApiError && err.code === 'administrator_required') {
        setErrorMessage('You do not have administrator privileges to perform this action.')
      } else if (err instanceof ApiError && err.code === 'not_found') {
        setErrorMessage('No such person was found. Please check the user ID and try again.')
      } else {
        setErrorMessage(
          err instanceof ApiError ? err.message : 'Could not disable two-factor authentication. Please try again.',
        )
      }
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="flex flex-col gap-6">
      <header>
        <h2 className="text-base font-semibold">Recovery</h2>
        <p className="text-sm text-muted-foreground">
          Locate a locked-out person by their user ID and disable their two-factor
          authentication so they can sign in again with just their mailbox password.
        </p>
      </header>

      <section className="flex max-w-lg flex-col gap-3 rounded-lg border p-4">
        <h3 className="text-sm font-medium">Disable two-factor authentication</h3>

        {errorMessage && (
          <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
            {errorMessage}
          </div>
        )}

        {successMessage && (
          <div role="status" className="rounded-lg bg-emerald-500/10 p-3 text-sm text-emerald-700 dark:text-emerald-400">
            {successMessage}
          </div>
        )}

        <form id={formId} className="flex items-end gap-2" onSubmit={handleDisable}>
          <div className="flex flex-1 flex-col gap-1.5">
            <Label htmlFor={`${formId}-user-id`}>User ID</Label>
            <Input
              id={`${formId}-user-id`}
              required
              value={userId}
              onChange={(event) => setUserId(event.target.value)}
              disabled={busy}
              placeholder="The locked-out person's user ID"
            />
          </div>
          <Button type="submit" variant="destructive" disabled={busy || !userId.trim()}>
            {busy ? 'Disabling…' : 'Disable two-factor authentication'}
          </Button>
        </form>
      </section>

      <section className="flex flex-col gap-3">
        <h3 className="text-sm font-medium">Recovery action history</h3>

        {actionsLoading && (
          <div className="flex max-w-2xl flex-col gap-1.5" role="status">
            <span className="sr-only">Loading recovery action history…</span>
            {Array.from({ length: 3 }).map((_, i) => (
              <Skeleton key={i} className="h-6 w-full" />
            ))}
          </div>
        )}

        {actionsError && (
          <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
            {actionsError instanceof ApiError && actionsError.code === 'administrator_required'
              ? 'You do not have administrator privileges to view this history.'
              : actionsError.message}
          </div>
        )}

        {actions && actions.length === 0 && (
          <p className="text-sm text-muted-foreground">No recovery actions recorded yet.</p>
        )}

        {actions && actions.length > 0 && (
          <table className="w-full max-w-2xl border-collapse text-sm">
            <thead>
              <tr className="border-b text-left text-muted-foreground">
                <th className="py-1.5 pr-2 font-medium">Administrator</th>
                <th className="py-1.5 pr-2 font-medium">Affected person</th>
                <th className="py-1.5 pr-2 font-medium">Action</th>
                <th className="py-1.5 pr-2 font-medium">When</th>
              </tr>
            </thead>
            <tbody>
              {actions.map((action) => (
                <tr key={action.id} className="border-b last:border-0">
                  <td className="py-1.5 pr-2">{action.administratorUserId}</td>
                  <td className="py-1.5 pr-2">{action.affectedUserId}</td>
                  <td className="py-1.5 pr-2">{action.action}</td>
                  <td className="py-1.5 pr-2">{action.createdAt}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </section>
    </div>
  )
}
