/**
 * `AccountRecoverySection` is the Recovery section of `/settings` (`settings-view.tsx`)
 * — administrator-only, rendered conditionally by that page based on
 * `session.isAdministrator` rather than behind a dedicated route/guard, since it's now
 * one section of the single settings page rather than its own destination (the former
 * `/admin` route and rail icon, both named "Admin recovery," are gone — this section
 * isn't named after "admin" or "restore" for the same reason the page it lives on
 * isn't: it's what a person with the authority to help does when a colleague is locked
 * out, not a special "admin mode"). Real enforcement remains server-side (the backend's
 * own `administrator_required` check on every request here); the conditional render is
 * UX, not security.
 *
 * "Locate a specific person": the only recovery endpoint this feature's
 * contract defines (`POST /api/v1/admin/users/{userID}/2fa/disable`) takes a `userID`
 * path parameter directly — there is no search-by-name/email endpoint in this feature's
 * contract (contracts/auth-api.md, contracts/frontend-api.md's Admin section).
 * "Locating" a locked-out person is therefore, in practice, entering (or pasting, e.g.
 * from a support ticket) that person's known `userID` here before disabling their
 * two-factor authentication.
 *
 * Below the disable-2FA action, a reviewable audit history lists every
 * recovery action recorded so far, via `use-recovery-actions.ts`.
 *
 * The disable result goes to the bottom message, except "no such person",
 * which is about the User ID field and stays next to it.
 */
import { useId, useState, type FormEvent } from 'react'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Skeleton } from '@/components/ui/skeleton'
import { useNotify } from '@/context/notify-context'
import { useRecoveryActions } from '@/hooks/use-recovery-actions'
import { adminDisableTwoFactor, ApiError } from '@/lib/api'
import { useT } from '@/i18n'
import { UnavailableIf } from '@/components/unavailable'
import { useOfflineReason } from '@/context/connection-context'

export function AccountRecoverySection() {
  const t = useT()
  const offlineReason = useOfflineReason()
  const [userId, setUserId] = useState('')
  const [busy, setBusy] = useState(false)
  const [errorMessage, setErrorMessage] = useState<string | null>(null)
  const formId = useId()
  const notify = useNotify()

  const { data: actions, error: actionsError, loading: actionsLoading, refetch } = useRecoveryActions()

  async function handleDisable(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setErrorMessage(null)
    const trimmedUserId = userId.trim()
    if (!trimmedUserId) return

    const startedAt = Date.now()
    setBusy(true)
    try {
      await adminDisableTwoFactor(trimmedUserId)
      notify({ tone: 'success', text: t('settings.recovery.disabledFor', { userId: trimmedUserId }), startedAt })
      setUserId('')
      refetch()
    } catch (err) {
      if (err instanceof ApiError && err.code === 'not_found') {
        setErrorMessage(t('settings.recovery.notFound'))
      } else if (err instanceof ApiError && err.code === 'administrator_required') {
        notify({ tone: 'danger', text: t('settings.recovery.adminOnly'), startedAt })
      } else {
        notify({
          tone: 'danger',
          text: err instanceof ApiError && err.message ? err.message : t('settings.recovery.disableFailed'),
          startedAt,
        })
      }
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="flex flex-col gap-6">
      <header>
        <h2 className="text-lg font-semibold">{t('settings.section.recovery')}</h2>
      </header>

      <section className="flex max-w-lg flex-col gap-3 rounded-lg border p-4">
        <h3 className="text-sm font-medium">{t('settings.recovery.disable')}</h3>

        {errorMessage && (
          <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
            {errorMessage}
          </div>
        )}

        <form id={formId} className="flex flex-col gap-2 sm:flex-row sm:items-end" onSubmit={handleDisable}>
          <div className="flex flex-1 flex-col gap-1.5">
            <Label htmlFor={`${formId}-user-id`}>{t('settings.recovery.userId')}</Label>
            <Input
              id={`${formId}-user-id`}
              required
              value={userId}
              onChange={(event) => setUserId(event.target.value)}
              disabled={busy}
              placeholder={t('settings.recovery.userIdPlaceholder')}
            />
          </div>
          <UnavailableIf reason={offlineReason}>
            <Button type="submit" variant="destructive" disabled={busy || !userId.trim()}>
              {busy ? t('settings.recovery.disabling') : t('settings.recovery.disable')}
            </Button>
          </UnavailableIf>
        </form>
      </section>

      <section className="flex flex-col gap-3">
        <h3 className="text-sm font-medium">{t('settings.recovery.history')}</h3>

        {actionsLoading && (
          <div className="flex max-w-2xl flex-col gap-1.5" role="status">
            <span className="sr-only">{t('settings.recovery.historyLoading')}</span>
            {Array.from({ length: 3 }).map((_, i) => (
              <Skeleton key={i} className="h-6 w-full" />
            ))}
          </div>
        )}

        {actionsError && (
          <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
            {actionsError instanceof ApiError && actionsError.code === 'administrator_required'
              ? t('settings.recovery.historyForbidden')
              : actionsError.message}
          </div>
        )}

        {actions && actions.length === 0 && (
          <p className="text-sm text-muted-foreground">{t('settings.recovery.historyEmpty')}</p>
        )}

        {actions && actions.length > 0 && (
          <div className="max-w-2xl overflow-x-auto">
            <table className="w-full border-collapse text-sm">
              <thead>
                <tr className="border-b text-start text-muted-foreground">
                  <th className="py-1.5 pe-2 font-medium">{t('settings.recovery.column.administrator')}</th>
                  <th className="py-1.5 pe-2 font-medium">{t('settings.recovery.column.affected')}</th>
                  <th className="py-1.5 pe-2 font-medium">{t('settings.recovery.column.action')}</th>
                  <th className="py-1.5 pe-2 font-medium">{t('settings.recovery.column.when')}</th>
                </tr>
              </thead>
              <tbody>
                {actions.map((action) => (
                  <tr key={action.id} className="border-b last:border-0">
                    <td className="py-1.5 pe-2">{action.administratorUserId}</td>
                    <td className="py-1.5 pe-2">{action.affectedUserId}</td>
                    <td className="py-1.5 pe-2">{action.action}</td>
                    <td className="py-1.5 pe-2">{action.createdAt}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>
    </div>
  )
}
