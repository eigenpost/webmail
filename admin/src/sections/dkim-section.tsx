/**
 * A domain's Signing keys page: its DKIM keys, the one signing and the spare waiting, with Rotate. The
 * mail server keeps two so rotating never waits on DNS; the spare's record has to be seen by the checks
 * before it can take over, so until then Rotate stays disabled and the record to publish shows on the
 * spare's row.
 */
import { useCallback, useState } from 'react'
import { KeyRoundIcon, RefreshCwIcon, PlusIcon } from 'lucide-react'
import { ApiError, listDkimKeys, removeDkimKey, rotateDkim } from '@eigenpost/api'
import type { DkimKey } from '@eigenpost/api/types'
import { Button } from '@eigenpost/ui/components/button'
import { DropdownMenuItem } from '@eigenpost/ui/components/dropdown-menu'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { cn } from '@eigenpost/ui/lib/utils'
import { AdminListSkeleton, AdminLoadError, ConfirmDialog, CopyButton, EmptyLine, Page, PageHeader, StatusBadge } from '@/sections/admin-shared'
import { RecordList } from '@/sections/domain-health'
import { RowMenu, UnavailableItem } from '@/data-table'
import { parseRecordLine } from '@/dns-record'
import { adminErrorText, useAdminLoad } from '@/use-admin'
import { useRouteDomain } from '@/domains-state'
import { useOfflineReason } from '@/offline'
import { formatDay } from '@/format'
import { useT } from '@/i18n'
import { FRAME } from '@/frame'

// The server removes the key that stopped signing this many days after a rotation.
const RETIRE_DAYS = 7

/** The key waiting to sign: not signing and not on its way out. */
function spareOf(keys: readonly DkimKey[]): DkimKey | undefined {
  return keys.find((key) => !key.signing && key.removeAt === null)
}

/** The signing key first, then the spare, then the ones on their way out. */
function rank(key: DkimKey): number {
  return key.signing ? 0 : key.removeAt === null ? 1 : 2
}

export function DkimSection() {
  const t = useT()
  const notify = useNotify()
  const offlineReason = useOfflineReason()
  const domain = useRouteDomain() ?? ''
  const load = useCallback(() => listDkimKeys(domain), [domain])
  const { data, error, reload } = useAdminLoad(load)
  const [rotated, setRotated] = useState<DkimKey[] | null>(null)
  const [busy, setBusy] = useState(false)
  const [removing, setRemoving] = useState<DkimKey | null>(null)
  // The day the current key goes, set when Rotate is asked; null while not asking.
  const [confirming, setConfirming] = useState<string | null>(null)
  // A rotation's answer shows at once; a later load replaces it.
  const shown = rotated ?? data
  const keys = shown === null ? null : [...shown].sort((a, b) => rank(a) - rank(b))
  const spare = keys === null ? undefined : spareOf(keys)
  const unpublished = spare !== undefined && spare.published !== true

  function refresh() {
    setRotated(null)
    reload()
  }

  async function addSpare() {
    const startedAt = Date.now()
    setBusy(true)
    try {
      setRotated(await rotateDkim(domain))
    } catch (err) {
      // Asked of a domain with one key, the server makes the spare and answers that it isn't
      // published yet: that is the spare being added, not a failure.
      const addedSpare = err instanceof ApiError && err.code === 'spare_not_published'
      if (!addedSpare) notify({ tone: 'danger', text: adminErrorText(err, 'admin.dkim.rotateFailed'), startedAt })
      refresh()
    } finally {
      setBusy(false)
    }
  }

  /** From the confirm dialog, which shows a failure itself. */
  async function rotate() {
    const startedAt = Date.now()
    setBusy(true)
    try {
      setRotated(await rotateDkim(domain))
      notify({ tone: 'success', text: t('admin.dkim.rotated'), startedAt })
    } catch (err) {
      refresh()
      throw err
    } finally {
      setBusy(false)
    }
  }

  function askRotate() {
    setConfirming(formatDay(new Date(Date.now() + RETIRE_DAYS * 24 * 60 * 60 * 1000).toISOString()))
  }

  const rotateReason = offlineReason ?? (unpublished ? t('admin.dkim.publishFirst') : undefined)

  return (
    <Page width="wide">
      <PageHeader title={t('admin.section.dkim')} lead={t('admin.dkim.lead')} count={keys?.length}>
        {keys !== null && (
          <UnavailableIf reason={rotateReason}>
            <Button type="button" disabled={busy} onClick={() => (spare === undefined ? void addSpare() : askRotate())}>
              {spare === undefined ? <PlusIcon data-icon="inline-start" /> : <RefreshCwIcon data-icon="inline-start" className={cn(busy && 'motion-safe:animate-spin')} />}
              {spare === undefined ? t('admin.dkim.addSpare') : t('admin.dkim.rotate')}
            </Button>
          </UnavailableIf>
        )}
      </PageHeader>

      {error !== null && <AdminLoadError error={error} fallback="admin.dkim.loadFailed" onRetry={refresh} />}
      {keys === null && error === null && <AdminListSkeleton rows={2} />}
      {keys !== null && keys.length === 0 && <EmptyLine>{t('admin.dkim.none')}</EmptyLine>}
      {keys !== null && keys.length > 0 && (
        <ul aria-label={t('admin.section.dkim')} className={`${FRAME} flex flex-col divide-y`}>
          {keys.map((key) => (
            <KeyRow key={key.selector} dkimKey={key} domain={domain} showRecord={unpublished && key === spare} onRemove={() => setRemoving(key)} />
          ))}
        </ul>
      )}

      <ConfirmDialog
        open={confirming !== null}
        title={t('admin.dkim.rotateTitle')}
        body={t('admin.dkim.rotateBody', { date: confirming ?? '' })}
        confirm={t('admin.dkim.rotate')}
        destructive={false}
        failed="admin.dkim.rotateFailed"
        onConfirm={rotate}
        onClose={() => setConfirming(null)}
      />
      <ConfirmDialog
        open={removing !== null}
        title={t('admin.dkim.removeTitle', { selector: removing?.selector ?? '' })}
        confirm={t('admin.remove')}
        failed="admin.dkim.removeFailed"
        onConfirm={async () => {
          if (removing === null) return
          await removeDkimKey(domain, removing.selector)
          refresh()
        }}
        onClose={() => setRemoving(null)}
      />
    </Page>
  )
}

function KeyRow({ dkimKey, domain, showRecord, onRemove }: { dkimKey: DkimKey; domain: string; showRecord: boolean; onRemove: () => void }) {
  const t = useT()
  const offlineReason = useOfflineReason()
  const record = showRecord && dkimKey.record !== '' ? parseRecordLine(dkimKey.record, domain) : null
  return (
    <li className="flex flex-col gap-2 px-3 py-2.5">
      <div className="flex items-center gap-3">
        <span aria-hidden="true" className="flex size-8 shrink-0 items-center justify-center rounded-md bg-muted text-muted-foreground">
          <KeyRoundIcon className="size-4" />
        </span>
        <span className="flex min-w-0 flex-1 flex-wrap items-center gap-x-3 gap-y-1">
          <code dir="ltr" className="font-mono text-sm font-medium break-all">
            {dkimKey.selector}
          </code>
          <KeyStatus dkimKey={dkimKey} />
        </span>
        <RowMenu label={t('admin.actionsFor', { name: dkimKey.selector })}>
          {dkimKey.signing ? (
            <UnavailableItem reason={t('admin.dkim.signingWith')}>{t('admin.removeEllipsis')}</UnavailableItem>
          ) : offlineReason !== undefined ? (
            <UnavailableItem reason={offlineReason}>{t('admin.removeEllipsis')}</UnavailableItem>
          ) : (
            <DropdownMenuItem variant="destructive" onClick={onRemove}>
              {t('admin.removeEllipsis')}
            </DropdownMenuItem>
          )}
        </RowMenu>
      </div>
      {record !== null && (
        <div className="ps-11">
          {record.kind === 'record' ? (
            <RecordList lines={[record]} />
          ) : (
            // A line the record reader doesn't know stays whole, to be copied as it is.
            <div className="flex items-start gap-1 rounded-md bg-muted/60 py-1 ps-2.5 pe-1">
              <code dir="ltr" className="min-w-0 flex-1 py-1 font-mono text-xs break-all whitespace-pre-wrap">
                {dkimKey.record}
              </code>
              <CopyButton text={dkimKey.record} label={t('admin.records.copy')} />
            </div>
          )}
        </div>
      )}
    </li>
  )
}

function KeyStatus({ dkimKey }: { dkimKey: DkimKey }) {
  const t = useT()
  if (dkimKey.signing) return <StatusBadge tone="good">{t('admin.dkim.signing')}</StatusBadge>
  if (dkimKey.removeAt !== null) {
    return <StatusBadge tone="neutral">{t('admin.dkim.removalOn', { date: formatDay(dkimKey.removeAt) })}</StatusBadge>
  }
  return <StatusBadge tone="neutral">{t('admin.dkim.spare')}</StatusBadge>
}
