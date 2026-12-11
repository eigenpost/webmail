/**
 * The admin app's Users page: everyone with an Eigenpost sign-in, whether they administer and whether
 * two-factor is on, filterable by role. An administrator makes or stops someone being one (never the
 * last), turns off a person's two-factor when they are locked out, sees where they are signed in and
 * signs out one session or all of them; each asks first. Signing oneself out everywhere ends this session too. A domain filter, all by default,
 * keeps only users with an address at it.
 */
import { useState } from 'react'
import { useSearchParams } from 'react-router'
import { ApiError, adminDisableTwoFactor, listUsers, setAdministrator, signOutUser } from '@eigenpost/api'
import type { AdminUser } from '@eigenpost/api/types'
import { useSession } from '@eigenpost/session/use-session'
import { DropdownMenuItem, DropdownMenuSeparator } from '@eigenpost/ui/components/dropdown-menu'
import { Tooltip, TooltipContent, TooltipTrigger } from '@eigenpost/ui/components/tooltip'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { AdminListSkeleton, AdminLoadError, ConfirmDialog, EmptyLine, Page, PageHeader, SearchableSelect, Segmented, StatusBadge } from '@/sections/admin-shared'
import { DataCell, DataRow, DataTable, Pager, RowMenu, SearchField, UnavailableItem } from '@/data-table'
import { matches, usePaged } from '@/list-state'
import { useAdminLoad } from '@/use-admin'
import { domainOf } from '@/patterns'
import { formatDay } from '@/format'
import { useT, type TranslationKey } from '@/i18n'
import { UserSessionsDialog } from '@/sections/user-sessions-dialog'

const COLUMNS = '@3xl:grid-cols-[minmax(0,2fr)_9rem_7rem_8rem_2.25rem]'

type Action = 'grant' | 'revoke' | 'disable2fa' | 'signOut'

interface Pending {
  user: AdminUser
  action: Action
}

const TITLES: Record<Action, TranslationKey> = {
  grant: 'admin.users.grantTitle',
  revoke: 'admin.users.revokeTitle',
  disable2fa: 'admin.users.disable2faTitle',
  signOut: 'admin.users.signOutTitle',
}

const CONFIRMS: Record<Action, TranslationKey> = {
  grant: 'admin.users.grant',
  revoke: 'admin.users.revoke',
  disable2fa: 'admin.users.disable2fa',
  signOut: 'admin.users.signOut',
}

/** All domains, as the domain filter's first choice; not a domain name, so it can't clash with one. */
const ALL_DOMAINS = '*'

type Role = 'all' | 'administrators' | 'members'
const ROLES: readonly Role[] = ['all', 'administrators', 'members']

export function UsersSection() {
  const t = useT()
  const notify = useNotify()
  const { session, setUnauthenticated } = useSession()
  const selfId = session.status === 'authenticated' ? session.userId : null
  const [params, setParams] = useSearchParams()
  const domain = params.get('domain')?.toLowerCase() || null
  const role: Role = ROLES.find((item) => item === params.get('role')) ?? 'all'
  // A link may name someone (?q=), as the Overview's two-factor row does.
  const [search, setSearch] = useState(() => params.get('q') ?? '')
  const { data, error, reload } = useAdminLoad(listUsers)
  const [pending, setPending] = useState<Pending | null>(null)
  const [sessionsOf, setSessionsOf] = useState<AdminUser | null>(null)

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

  const domainChoices = [
    { value: ALL_DOMAINS, label: t('admin.scope.all') },
    ...[...new Set([...(data ?? []).map((user) => domainOf(user.address)), ...(domain === null ? [] : [domain])])]
      .filter((name) => name !== '')
      .sort()
      .map((name) => ({ value: name, label: name })),
  ]

  function setParam(key: string, value: string | null) {
    setParams((previous) => {
      const next = new URLSearchParams(previous)
      if (value === null) next.delete(key)
      else next.set(key, value)
      return next
    })
  }

  const kept = pending
  const action = kept?.action ?? 'grant'
  const self = kept !== null && kept.user.id === selfId
  const warning: TranslationKey | null =
    action === 'revoke' && self ? 'admin.users.revokeSelf' : action === 'signOut' && self ? 'admin.users.signOutSelf' : action === 'disable2fa' ? 'admin.users.disable2faWarning' : null

  async function confirm() {
    if (pending === null) return
    const { user, action: what } = pending
    const startedAt = Date.now()
    try {
      if (what === 'grant' || what === 'revoke') await setAdministrator(user.id, what === 'grant')
      else if (what === 'disable2fa') await adminDisableTwoFactor(user.id)
      else await signOutUser(user.id)
    } catch (err) {
      if (err instanceof ApiError && err.code === 'last_administrator') throw new ApiError({ status: 409, code: 'last_administrator', message: t('admin.users.lastAdministrator') })
      throw err
    }
    // Signing oneself out everywhere ended this session too.
    if (what === 'signOut' && user.id === selfId) {
      setUnauthenticated()
      return
    }
    reload()
    notify({ tone: 'success', text: t('admin.users.done'), startedAt })
  }

  return (
    <Page width="wide">
      <PageHeader title={t('admin.section.users')} lead={t('admin.users.lead')} count={data !== null ? inDomain.length : undefined} />

      {error !== null && <AdminLoadError error={error} fallback="admin.users.loadFailed" onRetry={reload} />}
      {data === null && error === null && <AdminListSkeleton rows={3} />}
      {data !== null && (
        <div className="flex flex-col gap-3">
          <div className="flex flex-wrap items-center gap-2">
            <SearchField label={t('admin.users.search')} value={search} onChange={setSearch} />
            <Segmented
              label={t('admin.users.role')}
              value={role}
              options={ROLES.map((value) => ({ value, label: t(`admin.users.roles.${value}`, { count: counts[value] }) }))}
              onChange={(value) => setParam('role', value === 'all' ? null : value)}
            />
            <div className="w-full sm:w-56">
              <SearchableSelect
                label={t('admin.domain')}
                choices={domainChoices}
                value={domain ?? ALL_DOMAINS}
                searchLabel={t('admin.scope.search')}
                noMatch={t('admin.scope.noMatch')}
                onChange={(value) => setParam('domain', value === ALL_DOMAINS ? null : value)}
              />
            </div>
          </div>
          {rows.length === 0 ? (
            <EmptyLine>{search ? t('admin.noMatch') : t('admin.users.none')}</EmptyLine>
          ) : (
            <DataTable
              label={t('admin.section.users')}
              columns={COLUMNS}
              heads={[t('admin.address'), t('admin.users.role'), t('admin.users.twoFactor'), t('admin.users.joined'), <span key="actions" className="sr-only">{t('admin.actions')}</span>]}
            >
              {page.map((user) => (
                <UserRow key={user.id} user={user} self={user.id === selfId} onAct={(what) => setPending({ user, action: what })} onSessions={() => setSessionsOf(user)} />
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
        failed="admin.users.actionFailed"
        onConfirm={confirm}
        onClose={() => setPending(null)}
      />
      <UserSessionsDialog
        user={sessionsOf}
        onClose={() => setSessionsOf(null)}
        onSignOutEverywhere={(user) => {
          setSessionsOf(null)
          setPending({ user, action: 'signOut' })
        }}
      />
    </Page>
  )
}

function UserRow({ user, self, onAct, onSessions }: { user: AdminUser; self: boolean; onAct: (action: Action) => void; onSessions: () => void }) {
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
          {self && <StatusBadge tone="neutral">{t('admin.users.you')}</StatusBadge>}
        </span>
      </DataCell>
      <DataCell label={t('admin.users.role')}>
        {user.administrator ? (
          <StatusBadge tone="good">{t('admin.users.administrator')}</StatusBadge>
        ) : (
          <StatusBadge tone="neutral">{t('admin.users.member')}</StatusBadge>
        )}
      </DataCell>
      <DataCell label={t('admin.users.twoFactor')}>
        {user.twoFactor ? <StatusBadge tone="good">{t('admin.users.on')}</StatusBadge> : <StatusBadge tone="neutral">{t('admin.users.off')}</StatusBadge>}
      </DataCell>
      <DataCell label={t('admin.users.joined')}>
        <time dateTime={user.createdAt} className="text-xs tabular-nums">
          {formatDay(user.createdAt)}
        </time>
      </DataCell>
      <DataCell kind="actions">
        <RowMenu label={t('admin.actionsFor', { name: user.address })}>
          {user.administrator ? (
            <DropdownMenuItem onClick={() => onAct('revoke')}>{t('admin.users.revoke')}</DropdownMenuItem>
          ) : (
            <DropdownMenuItem onClick={() => onAct('grant')}>{t('admin.users.grant')}</DropdownMenuItem>
          )}
          {user.twoFactor ? (
            <DropdownMenuItem onClick={() => onAct('disable2fa')}>{t('admin.users.disable2fa')}</DropdownMenuItem>
          ) : (
            <UnavailableItem reason={t('admin.users.twoFactorOff')}>{t('admin.users.disable2fa')}</UnavailableItem>
          )}
          <DropdownMenuSeparator />
          <DropdownMenuItem onClick={onSessions}>{t('admin.users.showSessions')}</DropdownMenuItem>
          <DropdownMenuItem variant="destructive" onClick={() => onAct('signOut')}>
            {t('admin.users.signOut')}
          </DropdownMenuItem>
        </RowMenu>
      </DataCell>
    </DataRow>
  )
}
