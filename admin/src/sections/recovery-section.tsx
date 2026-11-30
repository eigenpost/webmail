/**
 * `AccountRecoverySection` is the admin app's Recovery page: what a person with the authority to
 * help does when a colleague is locked out of two-factor. Real enforcement is server-side (the
 * backend's own `administrator_required` check on every request here).
 *
 * "Locate a specific person": the only recovery endpoint this feature's
 * contract defines (`POST /api/v1/admin/users/{userID}/2fa/disable`) takes a `userID`
 * path parameter directly — there is no search-by-name/email endpoint in this feature's
 * contract (docs/api/accounts.md#administrators).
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
import { Button } from '@imapio/ui/components/button'
import { Input } from '@imapio/ui/components/input'
import { Label } from '@imapio/ui/components/label'
import { Skeleton } from '@imapio/ui/components/skeleton'
import { useNotify } from '@imapio/ui/lib/notify'
import { useRecoveryActions } from '@/use-recovery-actions'
import { adminDisableTwoFactor, ApiError } from '@imapio/api'
import { useT } from '@/i18n'
import { UnavailableIf } from '@imapio/ui/components/unavailable'
import { useOfflineReason } from '@/offline'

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
      notify({ tone: 'success', text: t('admin.recovery.disabledFor', { userId: trimmedUserId }), startedAt })
      setUserId('')
      refetch()
    } catch (err) {
      if (err instanceof ApiError && err.code === 'not_found') {
        setErrorMessage(t('admin.recovery.notFound'))
      } else if (err instanceof ApiError && err.code === 'administrator_required') {
        notify({ tone: 'danger', text: t('admin.recovery.adminOnly'), startedAt })
      } else {
        notify({
          tone: 'danger',
          text: err instanceof ApiError && err.message ? err.message : t('admin.recovery.disableFailed'),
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
        <h2 className="text-lg font-semibold">{t('admin.section.recovery')}</h2>
      </header>

      <section className="flex max-w-lg flex-col gap-3 rounded-lg border p-4">
        <h3 className="text-sm font-medium">{t('admin.recovery.disable')}</h3>

        {errorMessage && (
          <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
            {errorMessage}
          </div>
        )}

        <form id={formId} className="flex flex-col gap-2 sm:flex-row sm:items-end" onSubmit={handleDisable}>
          <div className="flex flex-1 flex-col gap-1.5">
            <Label htmlFor={`${formId}-user-id`}>{t('admin.recovery.userId')}</Label>
            <Input
              id={`${formId}-user-id`}
              required
              value={userId}
              onChange={(event) => setUserId(event.target.value)}
              disabled={busy}
              placeholder={t('admin.recovery.userIdPlaceholder')}
            />
          </div>
          <UnavailableIf reason={offlineReason}>
            <Button type="submit" variant="destructive" disabled={busy || !userId.trim()}>
              {busy ? t('admin.recovery.disabling') : t('admin.recovery.disable')}
            </Button>
          </UnavailableIf>
        </form>
      </section>

      <section className="flex flex-col gap-3">
        <h3 className="text-sm font-medium">{t('admin.recovery.history')}</h3>

        {actionsLoading && (
          <div className="flex max-w-2xl flex-col gap-1.5" role="status">
            <span className="sr-only">{t('admin.recovery.historyLoading')}</span>
            {Array.from({ length: 3 }).map((_, i) => (
              <Skeleton key={i} className="h-6 w-full" />
            ))}
          </div>
        )}

        {actionsError && (
          <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
            {actionsError instanceof ApiError && actionsError.code === 'administrator_required'
              ? t('admin.recovery.historyForbidden')
              : actionsError.message}
          </div>
        )}

        {actions && actions.length === 0 && (
          <p className="text-sm text-muted-foreground">{t('admin.recovery.historyEmpty')}</p>
        )}

        {actions && actions.length > 0 && (
          <div className="max-w-2xl overflow-x-auto">
            <table className="w-full border-collapse text-sm">
              <thead>
                <tr className="border-b text-start text-muted-foreground">
                  <th className="py-1.5 pe-2 font-medium">{t('admin.recovery.column.administrator')}</th>
                  <th className="py-1.5 pe-2 font-medium">{t('admin.recovery.column.affected')}</th>
                  <th className="py-1.5 pe-2 font-medium">{t('admin.recovery.column.action')}</th>
                  <th className="py-1.5 pe-2 font-medium">{t('admin.recovery.column.when')}</th>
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
