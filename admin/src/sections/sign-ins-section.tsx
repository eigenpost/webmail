/**
 * The admin app's Sign-ins page: the mail server's recent sign-in attempts, failed ones first, with the
 * address, where from and how, in plain words. Attempts come grouped as the server groups them, so one
 * row can stand for several. The table is shared with a mailbox's page.
 */
import { useCallback, useState } from 'react'
import { useSearchParams } from 'react-router'
import type { AdminSignIn } from '@eigenpost/api/types'
import { listSignIns } from '@eigenpost/api'
import { AdminListSkeleton, AdminLoadError, EmptyLine, Page, PageHeader, Segmented, StatusBadge, Time } from '@/sections/admin-shared'
import { DataCell, DataRow, DataTable, Pager, RefreshButton, SearchField } from '@/data-table'
import { matches, usePaged } from '@/list-state'
import { useAdminLoad } from '@/use-admin'
import { useT, type Translate, type TranslationKey } from '@/i18n'

/** Every result the mail server records, in words; one it may add later reads as a plain failure. */
const RESULTS: Record<string, TranslationKey> = {
  ok: 'admin.signIns.result.ok',
  baduser: 'admin.signIns.result.baduser',
  badpassword: 'admin.signIns.result.badcreds',
  badcreds: 'admin.signIns.result.badcreds',
  badchanbind: 'admin.signIns.result.badchanbind',
  badprotocol: 'admin.signIns.result.badprotocol',
  logindisabled: 'admin.signIns.result.logindisabled',
  system: 'admin.signIns.result.system',
  badfactor: 'admin.signIns.result.badfactor',
  factorasked: 'admin.signIns.result.factorasked',
  factorrequired: 'admin.signIns.result.factorrequired',
  ratelimited: 'admin.signIns.result.ratelimited',
  aborted: 'admin.signIns.result.aborted',
  error: 'admin.signIns.result.error',
}

/** Not a failure: signed in, or the right password with the second factor asked next. */
function signedInSoFar(result: string): boolean {
  return result === 'ok' || result === 'factorasked'
}

/** How someone signed in, as the mail server names it, in words people use. Unknown ones as sent. */
const PROTOCOLS: Record<string, TranslationKey> = {
  imap: 'admin.signIns.protocol.imap',
  smtp: 'admin.signIns.protocol.smtp',
  submission: 'admin.signIns.protocol.smtp',
  webmail: 'admin.signIns.protocol.browser',
  webaccount: 'admin.signIns.protocol.browser',
  webadmin: 'admin.signIns.protocol.browser',
  webapi: 'admin.signIns.protocol.api',
  httpapi: 'admin.signIns.protocol.api',
}

function protocolName(protocol: string, t: Translate): string {
  const key = PROTOCOLS[protocol.toLowerCase()]
  return key === undefined ? protocol.toUpperCase() : t(key)
}

/**
 * The program, in a word: a browser's name for a browser's long string, else the first product
 * ("Thunderbird", "curl"); "Mail app" when a mail protocol sent none.
 */
function agentName(signIn: AdminSignIn, t: Translate): string {
  const agent = signIn.userAgent.trim()
  if (agent === '') {
    const protocol = signIn.protocol.toLowerCase()
    return protocol === 'imap' || protocol === 'smtp' || protocol === 'submission' ? t('admin.signIns.agent.mailApp') : '–'
  }
  if (agent.startsWith('Mozilla/')) {
    if (/Edg\//.test(agent)) return 'Edge'
    if (/Firefox\//.test(agent)) return 'Firefox'
    if (/Chrome\//.test(agent)) return 'Chrome'
    if (/Safari\//.test(agent)) return 'Safari'
    return t('admin.signIns.protocol.browser')
  }
  return agent.split(/[/\s]/)[0] || agent
}

export function ResultBadge({ result }: { result: string }) {
  const t = useT()
  // Wraps instead of running into the next column when a translated label is longer than the column.
  return (
    <StatusBadge tone={signedInSoFar(result) ? 'good' : 'bad'} className="max-w-full whitespace-normal">
      {t(RESULTS[result] ?? 'admin.signIns.result.failed')}
    </StatusBadge>
  )
}

function Count({ signIn }: { signIn: AdminSignIn }) {
  const t = useT()
  if (signIn.count <= 1) return null
  return <span className="text-xs text-muted-foreground tabular-nums">{t('admin.signIns.times', { count: signIn.count })}</span>
}

const COLUMNS = '@3xl:grid-cols-[minmax(0,2fr)_9rem_minmax(0,1fr)_minmax(0,1fr)_minmax(0,1fr)_8rem]'
const MAILBOX_COLUMNS = '@3xl:grid-cols-[10rem_minmax(0,1fr)_minmax(0,1fr)_minmax(0,1fr)_8rem]'

/** Sign-ins as a table: the result, how, the app, from where and when; with the address on the server's list. */
export function SignInTable({ signIns, withAddress = false }: { signIns: readonly AdminSignIn[]; withAddress?: boolean }) {
  const t = useT()
  const columns = withAddress ? COLUMNS : MAILBOX_COLUMNS
  const heads = [t('admin.signIns.result'), t('admin.signIns.how'), t('admin.signIns.agent'), t('admin.signIns.from'), t('admin.signIns.when')]
  return (
    <DataTable label={t('admin.section.signIns')} columns={columns} heads={withAddress ? [t('admin.address'), ...heads] : heads}>
      {signIns.map((signIn, index) => (
        <DataRow key={`${signIn.address}-${signIn.at}-${index}`} columns={columns}>
          {withAddress && (
            <DataCell kind="main">
              <span className="break-all">{signIn.address || <span className="text-muted-foreground">–</span>}</span>
            </DataCell>
          )}
          <DataCell kind={withAddress ? undefined : 'main'} label={withAddress ? t('admin.signIns.result') : undefined}>
            <span className="flex flex-wrap items-center gap-1.5">
              <ResultBadge result={signIn.result} />
              <Count signIn={signIn} />
            </span>
          </DataCell>
          <DataCell label={t('admin.signIns.how')}>{protocolName(signIn.protocol, t)}</DataCell>
          <DataCell label={t('admin.signIns.agent')}>
            <span className="block truncate" title={signIn.userAgent || undefined}>
              {agentName(signIn, t)}
            </span>
          </DataCell>
          <DataCell label={t('admin.signIns.from')}>
            <code dir="ltr" className="font-mono text-xs break-all">
              {signIn.remoteIp}
            </code>
          </DataCell>
          <DataCell label={t('admin.signIns.when')}>
            <Time at={signIn.at} className="text-xs" />
          </DataCell>
        </DataRow>
      ))}
    </DataTable>
  )
}

export function SignInsSection() {
  const t = useT()
  const [params, setParams] = useSearchParams()
  const all = params.get('show') === 'all'
  const [search, setSearch] = useState('')
  const load = useCallback(() => listSignIns(all ? 'all' : 'failed'), [all])
  const signIns = useAdminLoad(load)
  const { data, error, reload } = signIns
  const rows = (data ?? []).filter((signIn) => matches(search, signIn.address, signIn.remoteIp, signIn.userAgent))
  const { page, pager } = usePaged(rows, `${all}|${search}`)

  return (
    <Page width="wide">
      <PageHeader title={t('admin.section.signIns')} lead={t('admin.signIns.lead')} count={data?.length}>
        <RefreshButton loadedAt={signIns.loadedAt} loading={signIns.loading} onRefresh={reload} />
      </PageHeader>

      <div className="flex flex-wrap items-center gap-2">
        <SearchField label={t('admin.signIns.search')} value={search} onChange={setSearch} />
        <Segmented
          label={t('admin.show')}
          value={all ? 'all' : 'failed'}
          options={[
            { value: 'failed', label: t('admin.signIns.failed') },
            { value: 'all', label: t('admin.signIns.all') },
          ]}
          onChange={(value) =>
            setParams((previous) => {
              const next = new URLSearchParams(previous)
              if (value === 'all') next.set('show', 'all')
              else next.delete('show')
              return next
            })
          }
        />
      </div>

      {error !== null && <AdminLoadError error={error} fallback="admin.signIns.loadFailed" onRetry={reload} />}
      {data === null && error === null && <AdminListSkeleton rows={4} />}
      {data !== null && rows.length === 0 && (
        <EmptyLine>{search ? t('admin.noMatch') : all ? t('admin.signIns.none') : t('admin.signIns.noneFailed')}</EmptyLine>
      )}
      {rows.length > 0 && (
        <div className="flex flex-col gap-3">
          <SignInTable signIns={page} withAddress />
          <Pager state={pager} />
        </div>
      )}
    </Page>
  )
}
