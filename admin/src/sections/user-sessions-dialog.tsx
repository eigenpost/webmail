/**
 * One person's sessions signed in now, opened from their row on the Users page: device, last address
 * and how long ago it was active, each with Sign out (asked first); Sign out everywhere hands back to
 * the page's own confirmation. The administrator's own session has no Sign out: that is signing out.
 */
import { useCallback, useState } from 'react'
import { ApiError, endUserSession, listUserSessions } from '@eigenpost/api'
import type { AdminUser, MySession } from '@eigenpost/api/types'
import { Button } from '@eigenpost/ui/components/button'
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@eigenpost/ui/components/dialog'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { FRAME } from '@/frame'
import { AdminListSkeleton, AdminLoadError, Age, ConfirmDialog, EmptyLine, StatusBadge } from '@/sections/admin-shared'
import { useAdminLoad } from '@/use-admin'
import { useT } from '@/i18n'

export function UserSessionsDialog({
  user,
  onClose,
  onSignOutEverywhere,
}: {
  /** Whose sessions; `null` closes the dialog. */
  user: AdminUser | null
  onClose: () => void
  onSignOutEverywhere: (user: AdminUser) => void
}) {
  const t = useT()
  const notify = useNotify()
  // The person stays while the dialog animates closed.
  const [kept, setKept] = useState(user)
  if (user !== null && user !== kept) setKept(user)
  const userId = user?.id ?? null
  const load = useCallback(() => listUserSessions(userId ?? ''), [userId])
  const { data, error, reload } = useAdminLoad(userId === null ? null : load)
  const [ending, setEnding] = useState<MySession | null>(null)
  const [endingKept, setEndingKept] = useState<MySession | null>(null)
  if (ending !== null && ending !== endingKept) setEndingKept(ending)

  const deviceName = (session: MySession) => session.device || t('admin.users.unknownDevice')

  async function endOne() {
    if (kept === null || ending === null) return
    const startedAt = Date.now()
    try {
      await endUserSession(kept.id, ending.id)
    } catch (err) {
      // Ended meanwhile: the outcome asked for holds.
      if (!(err instanceof ApiError && err.status === 404)) throw err
    }
    reload()
    notify({ tone: 'success', text: t('admin.users.done'), startedAt })
  }

  return (
    <Dialog
      open={user !== null}
      onOpenChange={(next) => {
        if (!next) onClose()
      }}
    >
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle className="break-words">{t('admin.users.sessionsTitle', { address: kept?.address ?? '' })}</DialogTitle>
        </DialogHeader>

        {error !== null && <AdminLoadError error={error} fallback="admin.users.sessionsFailed" onRetry={reload} />}
        {data === null && error === null && <AdminListSkeleton rows={2} />}
        {data !== null && data.length === 0 && <EmptyLine>{t('admin.users.noSessions')}</EmptyLine>}
        {data !== null && data.length > 0 && (
          <ul className={`${FRAME} flex flex-col divide-y`} aria-label={t('admin.users.sessions')}>
            {data.map((session) => (
              <li key={session.id} className="flex items-center justify-between gap-3 px-3 py-2.5">
                <div className="flex min-w-0 flex-col gap-0.5">
                  <span className="flex flex-wrap items-center gap-2 text-sm font-medium">
                    {deviceName(session)}
                    {session.current && <StatusBadge tone="neutral">{t('admin.users.thisSession')}</StatusBadge>}
                  </span>
                  <span className="text-xs break-all text-muted-foreground">
                    {session.lastAddress !== '' && <span className="tabular-nums">{session.lastAddress} · </span>}
                    <Age at={session.lastActiveAt} />
                  </span>
                </div>
                {!session.current && (
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    className="shrink-0"
                    aria-label={t('admin.users.endSessionNamed', { device: deviceName(session) })}
                    onClick={() => setEnding(session)}
                  >
                    {t('admin.signOut')}
                  </Button>
                )}
              </li>
            ))}
          </ul>
        )}

        <DialogFooter>
          <Button type="button" variant="outline" onClick={onClose}>
            {t('common.close')}
          </Button>
          <Button
            type="button"
            variant="destructive"
            onClick={() => {
              if (kept !== null) onSignOutEverywhere(kept)
            }}
          >
            {t('admin.users.signOut')}
          </Button>
        </DialogFooter>

        <ConfirmDialog
          open={ending !== null}
          title={t('admin.users.endSessionTitle', { device: endingKept === null ? '' : deviceName(endingKept) })}
          confirm={t('admin.signOut')}
          failed="admin.users.actionFailed"
          onConfirm={endOne}
          onClose={() => setEnding(null)}
        />
      </DialogContent>
    </Dialog>
  )
}
