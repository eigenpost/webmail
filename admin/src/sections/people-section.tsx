/**
 * The admin app's People page: everyone with an Imapio sign-in, whether they administer and whether
 * two-factor is on, filterable by role. An administrator makes or stops someone being one (never the
 * last), turns off a person's two-factor when they are locked out, or signs them out everywhere; each
 * asks first. Signing oneself out everywhere ends this session too. With a domain chosen in the top
 * bar, only people with an address at it.
 */
import { useState } from 'react'
import { useSearchParams } from 'react-router'
import { ApiError, adminDisableTwoFactor, listUsers, setAdministrator, signOutUser } from '@imapio/api'
import type { AdminUser } from '@imapio/api/types'
import { useSession } from '@imapio/session/use-session'
import { DropdownMenuItem, DropdownMenuSeparator } from '@imapio/ui/components/dropdown-menu'
import { Tooltip, TooltipContent, TooltipTrigger } from '@imapio/ui/components/tooltip'
import { useNotify } from '@imapio/ui/lib/notify'
import { AdminListSkeleton, AdminLoadError, ConfirmDialog, EmptyLine, Page, PageHeader, Segmented, StatusBadge } from '@/sections/admin-shared'
import { DataCell, DataRow, DataTable, Pager, RowMenu, SearchField, UnavailableItem } from '@/data-table'
import { matches, usePaged } from '@/list-state'
import { useAdminLoad } from '@/use-admin'
import { useScope } from '@/scope-state'
import { formatDay } from '@/format'
import { useT, type TranslationKey } from '@/i18n'

const COLUMNS = '@3xl:grid-cols-[minmax(0,2fr)_9rem_7rem_8rem_2.25rem]'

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

type Role = 'all' | 'administrators' | 'members'
const ROLES: readonly Role[] = ['all', 'administrators', 'members']

export function PeopleSection() {
  const t = useT()
  const notify = useNotify()
  const { session, setUnauthenticated } = useSession()
  const selfId = session.status === 'authenticated' ? session.userId : null
  const { domain } = useScope()
  const [params, setParams] = useSearchParams()
  const role: Role = ROLES.find((item) => item === params.get('role')) ?? 'all'
  const [search, setSearch] = useState('')
  const { data, error, reload } = useAdminLoad(listUsers)
  const [pending, setPending] = useState<Pending | null>(null)

  const inDomain = (data ?? []).filter((user) => domain === null || user.address.toLowerCase().endsWith(`@${domain}`))
  const rows = inDomain.filter(
    (user) =>
      (role === 'all' || (role === 'administrators') === user.administrator) && matches(search, user.address),
  )
  const { page, pager } = usePaged(rows, `${role}|${domain}|${search}`)
  const counts: Record<Role, number> = {
    all: inDomain.length,
    administrators: inDomain.filter((user) => user.administrator).length,
    members: inDomain.filter((user) => !user.administrator).length,
  }

  const kept = pending
  const action = kept?.action ?? 'grant'
  const self = kept !== null && kept.user.id === selfId
  const warning: TranslationKey | null =
    action === 'revoke' && self ? 'admin.people.revokeSelf' : action === 'signOut' && self ? 'admin.people.signOutSelf' : action === 'disable2fa' ? 'admin.people.disable2faWarning' : null

  async function confirm() {
    if (pending === null) return
    const { user, action: what } = pending
    const startedAt = Date.now()
    try {
      if (what === 'grant' || what === 'revoke') await setAdministrator(user.id, what === 'grant')
      else if (what === 'disable2fa') await adminDisableTwoFactor(user.id)
      else await signOutUser(user.id)
    } catch (err) {
      if (err instanceof ApiError && err.code === 'last_administrator') throw new ApiError({ status: 409, code: 'last_administrator', message: t('admin.people.lastAdministrator') })
      throw err
    }
    // Signing oneself out everywhere ended this session too.
    if (what === 'signOut' && user.id === selfId) {
      setUnauthenticated()
      return
    }
    reload()
    notify({ tone: 'success', text: t('admin.people.done'), startedAt })
  }

  return (
    <Page width="wide">
      <PageHeader title={t('admin.section.people')} count={data !== null ? inDomain.length : undefined} />

      {error !== null && <AdminLoadError error={error} fallback="admin.people.loadFailed" onRetry={reload} />}
      {data === null && error === null && <AdminListSkeleton rows={3} />}
      {data !== null && (
        <div className="flex flex-col gap-3">
          <div className="flex flex-wrap items-center gap-2">
            <SearchField label={t('admin.people.search')} value={search} onChange={setSearch} />
            <Segmented
              label={t('admin.people.role')}
              value={role}
              options={ROLES.map((value) => ({ value, label: t(`admin.people.roles.${value}`, { count: counts[value] }) }))}
              onChange={(value) =>
                setParams((previous) => {
                  const next = new URLSearchParams(previous)
                  if (value === 'all') next.delete('role')
                  else next.set('role', value)
                  return next
                })
              }
            />
          </div>
          {rows.length === 0 ? (
            <EmptyLine>{search ? t('admin.noMatch') : t('admin.people.none')}</EmptyLine>
          ) : (
            <DataTable
              label={t('admin.section.people')}
              columns={COLUMNS}
              heads={[t('admin.address'), t('admin.people.role'), t('admin.people.twoFactor'), t('admin.people.joined'), <span key="actions" className="sr-only">{t('admin.actions')}</span>]}
            >
              {page.map((user) => (
                <UserRow key={user.id} user={user} self={user.id === selfId} onAct={(what) => setPending({ user, action: what })} />
              ))}
            </DataTable>
          )}
          <Pager state={pager} />
        </div>
      )}
      <ConfirmDialog
        open={pending !== null}
        title={t(TITLES[action], { address: kept?.user.address ?? '' })}
        body={warning !== null ? t(warning) : undefined}
        confirm={t(CONFIRMS[action])}
        destructive={action !== 'grant'}
        failed="admin.people.actionFailed"
        onConfirm={confirm}
        onClose={() => setPending(null)}
      />
    </Page>
  )
}

function UserRow({ user, self, onAct }: { user: AdminUser; self: boolean; onAct: (action: Action) => void }) {
  const t = useT()
  return (
    <DataRow columns={COLUMNS}>
      <DataCell kind="main">
        <span className="flex min-w-0 items-center gap-2">
          {/* Long addresses are cut short; the whole one shows on hover and on focus. */}
          <Tooltip>
            <TooltipTrigger
              render={<span tabIndex={0} className="min-w-0 truncate rounded-sm font-medium outline-none focus-visible:ring-2 focus-visible:ring-ring" />}
            >
              {user.address}
            </TooltipTrigger>
            <TooltipContent className="break-all">{user.address}</TooltipContent>
          </Tooltip>
          {self && <StatusBadge tone="neutral">{t('admin.people.you')}</StatusBadge>}
        </span>
      </DataCell>
      <DataCell label={t('admin.people.role')}>
        {user.administrator ? (
          <StatusBadge tone="good">{t('admin.people.administrator')}</StatusBadge>
        ) : (
          <StatusBadge tone="neutral">{t('admin.people.member')}</StatusBadge>
        )}
      </DataCell>
      <DataCell label={t('admin.people.twoFactor')}>
        {user.twoFactor ? <StatusBadge tone="good">{t('admin.people.on')}</StatusBadge> : <StatusBadge tone="neutral">{t('admin.people.off')}</StatusBadge>}
      </DataCell>
      <DataCell label={t('admin.people.joined')}>
        <time dateTime={user.createdAt} className="text-xs tabular-nums">
          {formatDay(user.createdAt)}
        </time>
      </DataCell>
      <DataCell kind="actions">
        <RowMenu label={t('admin.actionsFor', { name: user.address })}>
          {user.administrator ? (
            <DropdownMenuItem onClick={() => onAct('revoke')}>{t('admin.people.revoke')}</DropdownMenuItem>
          ) : (
            <DropdownMenuItem onClick={() => onAct('grant')}>{t('admin.people.grant')}</DropdownMenuItem>
          )}
          {user.twoFactor ? (
            <DropdownMenuItem onClick={() => onAct('disable2fa')}>{t('admin.people.disable2fa')}</DropdownMenuItem>
          ) : (
            <UnavailableItem reason={t('admin.people.twoFactorOff')}>{t('admin.people.disable2fa')}</UnavailableItem>
          )}
          <DropdownMenuSeparator />
          <DropdownMenuItem variant="destructive" onClick={() => onAct('signOut')}>
            {t('admin.people.signOut')}
          </DropdownMenuItem>
        </RowMenu>
      </DataCell>
    </DataRow>
  )
}
