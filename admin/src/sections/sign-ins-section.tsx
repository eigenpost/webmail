/**
 * The admin app's Sign-ins page: the mail server's recent sign-in attempts, failed ones first, with the
 * address, where from and how, in plain words. Attempts come grouped as the server groups them, so one
 * row can stand for several. With a domain chosen in the top bar, only addresses at it. The stacked
 * list is shared with a mailbox's panel.
 */
import { useCallback, useState } from 'react'
import { useSearchParams } from 'react-router'
import type { AdminSignIn } from '@imapio/api/types'
import { listSignIns } from '@imapio/api'
import { AdminListSkeleton, AdminLoadError, EmptyLine, Page, PageHeader, Segmented, StatusBadge, Time } from '@/sections/admin-shared'
import { DataCell, DataRow, DataTable, Pager, RefreshButton, SearchField } from '@/data-table'
import { matches, usePaged } from '@/list-state'
import { useAdminLoad } from '@/use-admin'
import { useScope } from '@/scope-state'
import { useT, type Translate, type TranslationKey } from '@/i18n'

const RESULTS: Record<string, TranslationKey> = {
  ok: 'admin.signIns.result.ok',
  badcreds: 'admin.signIns.result.badcreds',
  badprotocol: 'admin.signIns.result.badprotocol',
  ratelimited: 'admin.signIns.result.ratelimited',
  aborted: 'admin.signIns.result.aborted',
  error: 'admin.signIns.result.error',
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

function ResultBadge({ result }: { result: string }) {
  const t = useT()
  const key = RESULTS[result]
  return <StatusBadge tone={result === 'ok' ? 'good' : 'bad'}>{key === undefined ? result : t(key)}</StatusBadge>
}

function Count({ signIn }: { signIn: AdminSignIn }) {
  const t = useT()
  if (signIn.count <= 1) return null
  return <span className="text-xs text-muted-foreground tabular-nums">{t('admin.signIns.times', { count: signIn.count })}</span>
}

/** Sign-ins as a stacked list, for a narrow panel. */
export function SignInList({ signIns }: { signIns: AdminSignIn[] }) {
  const t = useT()
  return (
    <ul className="flex flex-col divide-y rounded-lg border">
      {signIns.map((signIn, index) => (
        <li key={`${signIn.at}-${index}`} className="flex flex-col gap-1 px-3 py-2 text-sm">
          <span className="flex flex-wrap items-center gap-1.5">
            <ResultBadge result={signIn.result} />
            <Count signIn={signIn} />
            <Time at={signIn.at} className="ms-auto text-xs text-muted-foreground" />
          </span>
          <span className="flex flex-wrap gap-x-2 text-xs text-muted-foreground">
            <span>{protocolName(signIn.protocol, t)}</span>
            <span title={signIn.userAgent || undefined}>{agentName(signIn, t)}</span>
            <code dir="ltr" className="font-mono break-all">
              {signIn.remoteIp}
            </code>
          </span>
        </li>
      ))}
    </ul>
  )
}

const COLUMNS = '@3xl:grid-cols-[minmax(0,2fr)_9rem_minmax(0,1fr)_minmax(0,1fr)_minmax(0,1fr)_8rem]'

export function SignInsSection() {
  const t = useT()
  const { domain } = useScope()
  const [params, setParams] = useSearchParams()
  const all = params.get('show') === 'all'
  const [search, setSearch] = useState('')
  const load = useCallback(() => listSignIns(all ? 'all' : 'failed', domain ?? undefined), [all, domain])
  const signIns = useAdminLoad(load)
  const { data, error, reload } = signIns
  const rows = (data ?? []).filter((signIn) => matches(search, signIn.address, signIn.remoteIp, signIn.userAgent))
  const { page, pager } = usePaged(rows, `${all}|${domain}|${search}`)

  return (
    <Page width="wide">
      <PageHeader title={t('admin.section.signIns')} count={data?.length}>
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
          <DataTable
            label={t('admin.section.signIns')}
            columns={COLUMNS}
            heads={[t('admin.address'), t('admin.signIns.result'), t('admin.signIns.how'), t('admin.signIns.agent'), t('admin.signIns.from'), t('admin.signIns.when')]}
          >
            {page.map((signIn, index) => (
              <DataRow key={`${signIn.address}-${signIn.at}-${index}`} columns={COLUMNS}>
                <DataCell kind="main">
                  <span className="break-all">{signIn.address || <span className="text-muted-foreground">–</span>}</span>
                </DataCell>
                <DataCell label={t('admin.signIns.result')}>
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
          <Pager state={pager} />
        </div>
      )}
    </Page>
  )
}
