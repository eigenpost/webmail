/**
 * The admin app's Sign-ins page: the mail server's recent sign-in attempts, failed ones first, with
 * the address, where from and how. Attempts come grouped as the server groups them, so one row can
 * stand for several. The rows are shared with a mailbox's detail.
 */
import { useCallback, useState } from 'react'
import type { AdminSignIn } from '@imapio/api/types'
import { listSignIns } from '@imapio/api'
import { formatFullDate, formatMessageDate } from '@imapio/i18n/format-date'
import { AdminHeader, AdminListSkeleton, AdminLoadError, Cell, ColumnHeads, EmptyLine, Segmented, StatusBadge } from '@/sections/admin-shared'
import { useAdminLoad } from '@/use-admin'
import { useT, type TranslationKey } from '@/i18n'

const RESULTS: Record<string, TranslationKey> = {
  ok: 'admin.signIns.result.ok',
  badcreds: 'admin.signIns.result.badcreds',
  badprotocol: 'admin.signIns.result.badprotocol',
  ratelimited: 'admin.signIns.result.ratelimited',
  aborted: 'admin.signIns.result.aborted',
  error: 'admin.signIns.result.error',
}

function ResultBadge({ result }: { result: string }) {
  const t = useT()
  const key = RESULTS[result]
  return <StatusBadge tone={result === 'ok' ? 'good' : 'bad'}>{key === undefined ? result : t(key)}</StatusBadge>
}

const COLUMNS_WITH_ADDRESS = '@3xl:grid-cols-[minmax(0,2fr)_7rem_minmax(0,1.5fr)_minmax(0,1fr)_8rem]'
const COLUMNS_WITHOUT_ADDRESS = '@3xl:grid-cols-[7rem_minmax(0,1.5fr)_minmax(0,1fr)_8rem]'

/**
 * Sign-in attempts as rows: a table at desktop width, stacked on a phone. `stacked` keeps them stacked
 * at any width, for a narrow panel.
 */
export function SignInRows({ signIns, showAddress, stacked = false }: { signIns: AdminSignIn[]; showAddress: boolean; stacked?: boolean }) {
  const t = useT()
  if (stacked) return <StackedSignIns signIns={signIns} />
  const columns = showAddress ? COLUMNS_WITH_ADDRESS : COLUMNS_WITHOUT_ADDRESS
  const heads = [
    ...(showAddress ? [t('admin.address')] : []),
    t('admin.signIns.result'),
    t('admin.signIns.from'),
    t('admin.signIns.how'),
    t('admin.signIns.when'),
  ]
  return (
    <div className="flex flex-col gap-1">
      <ColumnHeads columns={heads} className={columns} />
      <ul className="flex flex-col gap-1">
        {signIns.map((signIn, index) => (
          <li
            key={`${signIn.address}-${signIn.at}-${index}`}
            className={`grid grid-cols-2 gap-x-4 gap-y-2 rounded-lg border p-3 text-sm @3xl:items-center ${columns}`}
          >
            {showAddress && (
              <Cell label={t('admin.address')} className="col-span-2 @3xl:col-span-1">
                <span className="break-all">{signIn.address}</span>
              </Cell>
            )}
            <Cell label={t('admin.signIns.result')}>
              <span className="flex flex-wrap items-center gap-1.5">
                <ResultBadge result={signIn.result} />
                {signIn.count > 1 && (
                  <span className="text-xs text-muted-foreground tabular-nums">{t('admin.signIns.times', { count: signIn.count })}</span>
                )}
              </span>
            </Cell>
            <Cell label={t('admin.signIns.from')}>
              <code dir="ltr" className="font-mono text-xs break-all">
                {signIn.remoteIp}
              </code>
            </Cell>
            <Cell label={t('admin.signIns.how')}>
              <span className="flex flex-col text-xs">
                <span className="uppercase">{[signIn.protocol, signIn.mechanism].filter(Boolean).join(' · ')}</span>
                {signIn.userAgent && <span className="break-words text-muted-foreground">{signIn.userAgent}</span>}
              </span>
            </Cell>
            <Cell label={t('admin.signIns.when')}>
              <time dateTime={signIn.at} title={formatFullDate(signIn.at)} className="text-xs tabular-nums">
                {formatMessageDate(signIn.at)}
              </time>
            </Cell>
          </li>
        ))}
      </ul>
    </div>
  )
}

function StackedSignIns({ signIns }: { signIns: AdminSignIn[] }) {
  const t = useT()
  return (
    <ul className="flex flex-col divide-y rounded-lg border">
      {signIns.map((signIn, index) => (
        <li key={`${signIn.at}-${index}`} className="flex flex-col gap-1 p-3 text-sm">
          <span className="flex flex-wrap items-center gap-1.5">
            <ResultBadge result={signIn.result} />
            {signIn.count > 1 && (
              <span className="text-xs text-muted-foreground tabular-nums">{t('admin.signIns.times', { count: signIn.count })}</span>
            )}
            <time dateTime={signIn.at} title={formatFullDate(signIn.at)} className="ms-auto text-xs text-muted-foreground tabular-nums">
              {formatMessageDate(signIn.at)}
            </time>
          </span>
          <span className="flex flex-wrap gap-x-2 text-xs">
            <span className="sr-only">{t('admin.signIns.from')}</span>
            <code dir="ltr" className="font-mono break-all">
              {signIn.remoteIp}
            </code>
            <span className="uppercase text-muted-foreground">{[signIn.protocol, signIn.mechanism].filter(Boolean).join(' · ')}</span>
          </span>
          {signIn.userAgent && <span className="text-xs break-words text-muted-foreground">{signIn.userAgent}</span>}
        </li>
      ))}
    </ul>
  )
}

export function SignInsSection() {
  const t = useT()
  const [all, setAll] = useState(false)
  const load = useCallback(() => listSignIns(all ? 'all' : 'failed'), [all])
  const { data, error, reload } = useAdminLoad(load)

  return (
    <div className="flex max-w-5xl flex-col gap-6">
      <AdminHeader title="admin.section.signIns">
        <Segmented
          label={t('admin.signIns.show')}
          value={all ? 'all' : 'failed'}
          options={[
            { value: 'failed', label: t('admin.signIns.failed') },
            { value: 'all', label: t('admin.signIns.all') },
          ]}
          onChange={(value) => setAll(value === 'all')}
        />
      </AdminHeader>

      {error !== null && <AdminLoadError error={error} fallback="admin.signIns.loadFailed" onRetry={reload} />}
      {data === null && error === null && <AdminListSkeleton rows={4} />}
      {data !== null && data.length === 0 && <EmptyLine>{all ? t('admin.signIns.none') : t('admin.signIns.noneFailed')}</EmptyLine>}
      {data !== null && data.length > 0 && <SignInRows signIns={data} showAddress />}
    </div>
  )
}
