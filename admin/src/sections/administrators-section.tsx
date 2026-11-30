/**
 * The admin app's Administrators page: everyone with an Imapio sign-in, whether they administer and
 * whether two-factor is on. An administrator makes or stops someone being one (never the last), turns
 * off a person's two-factor, or signs them out everywhere; each asks first. Signing oneself out
 * everywhere ends this session too.
 */
import { useState } from 'react'
import { ApiError, adminDisableTwoFactor, listUsers, setAdministrator, signOutUser } from '@imapio/api'
import type { AdminUser } from '@imapio/api/types'
import { formatCompactTimestamp, formatFullDate } from '@imapio/i18n/format-date'
import { useSession } from '@imapio/session/use-session'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@imapio/ui/components/alert-dialog'
import { Button } from '@imapio/ui/components/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@imapio/ui/components/dropdown-menu'
import { Notice } from '@imapio/ui/components/notice'
import { useNotify } from '@imapio/ui/lib/notify'
import { EllipsisIcon } from 'lucide-react'
import { AdminHeader, AdminListSkeleton, AdminLoadError, Cell, ColumnHeads, EmptyLine, StatusBadge } from '@/sections/admin-shared'
import { adminErrorText, useAdminLoad } from '@/use-admin'
import { useT, type TranslationKey } from '@/i18n'

// Every track fixed or a share, so the heads line up with the rows.
const COLUMNS = '@3xl:grid-cols-[minmax(0,2fr)_9rem_8rem_7rem_2rem]'

type Action = 'grant' | 'revoke' | 'disable2fa' | 'signOut'

interface Pending {
  user: AdminUser
  action: Action
}

const TITLES: Record<Action, TranslationKey> = {
  grant: 'admin.people.grantTitle',
  revoke: 'admin.people.revokeTitle',
  disable2fa: 'admin.people.disable2faTitle',
  signOut: 'admin.people.signOutTitle',
}

const CONFIRMS: Record<Action, TranslationKey> = {
  grant: 'admin.people.grant',
  revoke: 'admin.people.revoke',
  disable2fa: 'admin.people.disable2fa',
  signOut: 'admin.people.signOut',
}

export function AdministratorsSection() {
  const t = useT()
  const { session } = useSession()
  const selfId = session.status === 'authenticated' ? session.userId : null
  const { data, error, reload } = useAdminLoad(listUsers)
  const [pending, setPending] = useState<Pending | null>(null)

  return (
    <div className="flex max-w-5xl flex-col gap-6">
      <AdminHeader title="admin.section.administrators" />
      {error !== null && <AdminLoadError error={error} fallback="admin.people.loadFailed" onRetry={reload} />}
      {data === null && error === null && <AdminListSkeleton rows={3} />}
      {data !== null && data.length === 0 && <EmptyLine>{t('admin.people.none')}</EmptyLine>}
      {data !== null && data.length > 0 && (
        <div className="flex flex-col gap-1">
          <ColumnHeads
            className={COLUMNS}
            columns={[t('admin.address'), t('admin.people.role'), t('admin.people.twoFactor'), t('admin.people.joined'), '']}
          />
          <ul className="flex flex-col gap-1">
            {data.map((user) => (
              <UserRow key={user.id} user={user} self={user.id === selfId} onAct={(action) => setPending({ user, action })} />
            ))}
          </ul>
        </div>
      )}
      <ConfirmDialog pending={pending} self={pending !== null && pending.user.id === selfId} onClose={() => setPending(null)} onDone={reload} />
    </div>
  )
}

function UserRow({ user, self, onAct }: { user: AdminUser; self: boolean; onAct: (action: Action) => void }) {
  const t = useT()
  return (
    <li className={`grid grid-cols-2 gap-x-4 gap-y-2 rounded-lg border p-3 text-sm @3xl:items-center ${COLUMNS}`}>
      <Cell label={t('admin.address')} className="col-span-2 @3xl:col-span-1">
        <span className="flex flex-wrap items-center gap-2">
          <span className="break-all">{user.address}</span>
          {self && <StatusBadge tone="neutral">{t('admin.people.you')}</StatusBadge>}
        </span>
      </Cell>
      <Cell label={t('admin.people.role')}>
        {user.administrator ? (
          <StatusBadge tone="good">{t('admin.people.administrator')}</StatusBadge>
        ) : (
          <span className="text-muted-foreground">{t('admin.people.member')}</span>
        )}
      </Cell>
      <Cell label={t('admin.people.twoFactor')}>
        <span className={user.twoFactor ? undefined : 'text-muted-foreground'}>
          {user.twoFactor ? t('admin.people.on') : t('admin.people.off')}
        </span>
      </Cell>
      <Cell label={t('admin.people.joined')}>
        <time dateTime={user.createdAt} title={formatFullDate(user.createdAt)} className="tabular-nums">
          {formatCompactTimestamp(user.createdAt)}
        </time>
      </Cell>
      <div className="flex items-end justify-end">
        <DropdownMenu>
          <DropdownMenuTrigger
            render={<Button type="button" variant="ghost" size="icon-sm" aria-label={t('admin.people.actionsFor', { address: user.address })} />}
          >
            <EllipsisIcon />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="w-56">
            {user.administrator ? (
              <DropdownMenuItem onClick={() => onAct('revoke')}>{t('admin.people.revoke')}</DropdownMenuItem>
            ) : (
              <DropdownMenuItem onClick={() => onAct('grant')}>{t('admin.people.grant')}</DropdownMenuItem>
            )}
            <DropdownMenuItem disabled={!user.twoFactor} onClick={() => onAct('disable2fa')}>
              {t('admin.people.disable2fa')}
            </DropdownMenuItem>
            <DropdownMenuSeparator />
            <DropdownMenuItem variant="destructive" onClick={() => onAct('signOut')}>
              {t('admin.people.signOut')}
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
    </li>
  )
}

function ConfirmDialog({
  pending,
  self,
  onClose,
  onDone,
}: {
  pending: Pending | null
  self: boolean
  onClose: () => void
  onDone: () => void
}) {
  const t = useT()
  const notify = useNotify()
  const { setUnauthenticated } = useSession()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [kept, setKept] = useState(pending)
  const [keptSelf, setKeptSelf] = useState(self)
  if (pending !== null && pending !== kept) {
    setKept(pending)
    setKeptSelf(self)
    setError(null)
  }

  async function handleConfirm() {
    if (pending === null) return
    const { user, action } = pending
    const startedAt = Date.now()
    setBusy(true)
    setError(null)
    try {
      if (action === 'grant' || action === 'revoke') await setAdministrator(user.id, action === 'grant')
      else if (action === 'disable2fa') await adminDisableTwoFactor(user.id)
      else await signOutUser(user.id)
      onClose()
      // Signing oneself out everywhere ended this session too.
      if (action === 'signOut' && self) {
        setUnauthenticated()
        return
      }
      onDone()
      notify({ tone: 'success', text: t('admin.people.done'), startedAt })
    } catch (err) {
      if (err instanceof ApiError && err.code === 'last_administrator') setError(t('admin.people.lastAdministrator'))
      else setError(adminErrorText(err, 'admin.people.actionFailed'))
    } finally {
      setBusy(false)
    }
  }

  const action = kept?.action ?? 'grant'
  const warning: TranslationKey | null =
    action === 'revoke' && keptSelf ? 'admin.people.revokeSelf' : action === 'signOut' && keptSelf ? 'admin.people.signOutSelf' : null

  return (
    <AlertDialog
      open={pending !== null}
      onOpenChange={(next) => {
        if (!next && !busy) onClose()
      }}
    >
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle className="break-all">{t(TITLES[action], { address: kept?.user.address ?? '' })}</AlertDialogTitle>
        </AlertDialogHeader>
        {warning !== null && <p className="text-sm text-muted-foreground">{t(warning)}</p>}
        {error && <Notice tone="danger">{error}</Notice>}
        <AlertDialogFooter>
          <AlertDialogCancel disabled={busy}>{t('common.cancel')}</AlertDialogCancel>
          <AlertDialogAction
            variant={action === 'grant' ? 'default' : 'destructive'}
            disabled={busy}
            focusableWhenDisabled
            onClick={() => void handleConfirm()}
          >
            {t(CONFIRMS[action])}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}
