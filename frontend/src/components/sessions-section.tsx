/**
 * Settings → Security and devices → Signed in: this user's sessions signed in now, this one first, each other one
 * with its own Sign out; then Sign out everywhere else. An ended session is signed out at its next
 * request, so the row goes at once.
 */
import { useCallback, useEffect, useState } from 'react'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@eigenpost/ui/components/alert-dialog'
import { Button } from '@eigenpost/ui/components/button'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { StatusBadge } from '@eigenpost/ui/components/status-badge'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { cn } from '@eigenpost/ui/lib/utils'
import { formatFullDate, formatMessageDate } from '@eigenpost/i18n/format-date'
import type { MySession } from '@eigenpost/api/types'
import { ApiError, endOtherSessions, endSession, listMySessions } from '@/lib/api'
import { ROW, SettingsGroup } from '@/components/settings/rows'
import { useOfflineReason } from '@/context/connection-context'
import { useClock } from '@/hooks/use-clock'
import { useT } from '@/i18n'

/** What the confirmation is for: one other session, or every other one. */
type Confirming = { kind: 'one'; session: MySession } | { kind: 'others' } | null

/** How many sign-ins show before Show all: this device and the five latest. */
const SHOWN = 6

export function SessionsSection() {
  const t = useT()
  const notify = useNotify()
  const clock = useClock()
  const offlineReason = useOfflineReason()
  const [sessions, setSessions] = useState<MySession[] | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [confirming, setConfirming] = useState<Confirming>(null)
  // The dialog's words stay while it animates closed.
  const [kept, setKept] = useState<Exclude<Confirming, null>>({ kind: 'others' })
  const [ending, setEnding] = useState(false)

  const load = useCallback(() => {
    setError(null)
    listMySessions()
      .then(setSessions)
      .catch((err: unknown) => {
        setError(err instanceof ApiError && err.message ? err.message : t('settings.security.sessions.loadFailed'))
      })
  }, [t])

  useEffect(load, [load])

  function ask(next: Exclude<Confirming, null>) {
    setKept(next)
    setConfirming(next)
  }

  const [all, setAll] = useState(false)
  const deviceName = (session: MySession) => session.device || t('settings.security.signIns.unknownDevice')

  async function handleConfirm() {
    const what = confirming
    if (what === null) return
    const startedAt = Date.now()
    setConfirming(null)
    setEnding(true)
    try {
      if (what.kind === 'one') {
        try {
          await endSession(what.session.id)
        } catch (err) {
          // Already ended elsewhere: the outcome asked for holds.
          if (!(err instanceof ApiError && err.status === 404)) throw err
        }
        setSessions((current) => current?.filter((session) => session.id !== what.session.id) ?? current)
        notify({ tone: 'success', text: t('settings.security.sessions.ended', { device: deviceName(what.session) }), startedAt })
      } else {
        const ended = await endOtherSessions()
        setSessions((current) => current?.filter((session) => session.current) ?? current)
        notify({ tone: 'success', text: t('settings.security.signIns.ended', { count: ended }), startedAt })
      }
    } catch (err) {
      const fallback = what.kind === 'one' ? t('settings.security.sessions.endFailed') : t('settings.security.signIns.endFailed')
      notify({ tone: 'danger', text: err instanceof ApiError && err.message ? err.message : fallback, startedAt })
      load()
    } finally {
      setEnding(false)
    }
  }

  // This device first, then the latest; the rest wait behind Show all, so the list stays a glance.
  const ordered = sessions === null ? [] : [...sessions].sort((a, b) => Number(b.current) - Number(a.current) || b.lastActiveAt.localeCompare(a.lastActiveAt))

  // Unknown (still loading or failed) keeps Sign out everywhere else offered.
  const noOthers = sessions !== null && !sessions.some((session) => !session.current)
  const othersReason = offlineReason ?? (noOthers ? t('settings.security.signIns.noOthers') : undefined)

  return (
    <SettingsGroup
      anchor="sessions"
      title={t('settings.security.sessions.title')}
      actions={
          <UnavailableIf reason={othersReason}>
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={ending}
              focusableWhenDisabled
              className="pointer-coarse:h-11"
              onClick={() => ask({ kind: 'others' })}
            >
              {t('settings.security.signIns.endOthers')}
            </Button>
          </UnavailableIf>
      }
    >
      {error !== null && (
        <div role="alert" className={cn(ROW, 'flex flex-wrap items-center gap-2 text-sm text-destructive')}>
          <span>{error}</span>
          <Button type="button" variant="outline" size="xs" onClick={load}>
            {t('settings.shared.retry')}
          </Button>
        </div>
      )}

      {sessions === null && error === null && (
        <div role="status" className={ROW}>
          <span className="sr-only">{t('settings.security.sessions.loading')}</span>
          <Skeleton className="h-10 w-full" />
        </div>
      )}

      {sessions !== null && sessions.length > 0 && (
        <ul className="flex flex-col divide-y">
          {(all ? ordered : ordered.slice(0, SHOWN)).map((session) => (
            <li key={session.id} className={cn(ROW, 'flex flex-wrap items-center justify-between gap-x-6 gap-y-2.5')}>
              <div className="flex min-w-0 flex-[1_1_12rem] flex-col gap-0.5">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="min-w-0 text-sm font-medium wrap-anywhere">{deviceName(session)}</span>
                  {session.current && <StatusBadge tone="neutral">{t('settings.security.signIns.thisDevice')}</StatusBadge>}
                </div>
                <span className="text-xs wrap-anywhere text-muted-foreground tabular-nums">
                  {session.lastAddress}
                  {session.lastAddress !== '' && ' · '}
                  <time dateTime={session.lastActiveAt} title={formatFullDate(session.lastActiveAt, undefined, clock)}>
                    {t('settings.security.sessions.lastActive', {
                      date: formatMessageDate(session.lastActiveAt, undefined, undefined, clock),
                    })}
                  </time>
                </span>
              </div>
              {!session.current && (
                <UnavailableIf reason={offlineReason}>
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    disabled={ending}
                    focusableWhenDisabled
                    className="shrink-0 pointer-coarse:h-11"
                    aria-label={t('settings.security.sessions.endNamed', { device: deviceName(session) })}
                    onClick={() => ask({ kind: 'one', session })}
                  >
                    {t('settings.security.signIns.signOut')}
                  </Button>
                </UnavailableIf>
              )}
            </li>
          ))}
        </ul>
      )}

      {sessions !== null && sessions.length > SHOWN && (
        <div className={ROW}>
          <Button type="button" variant="ghost" size="sm" className="-mx-2 pointer-coarse:h-11" aria-expanded={all} onClick={() => setAll(!all)}>
            {all ? t('settings.security.sessions.showFewer') : t('settings.security.sessions.showAll', { count: sessions.length })}
          </Button>
        </div>
      )}

      {/* The button carries the reason as its description, so it is read once, with the button. */}
      {othersReason !== undefined && (
        <p aria-hidden="true" className={cn(ROW, 'text-xs text-muted-foreground')}>
          {othersReason}
        </p>
      )}

      <AlertDialog open={confirming !== null} onOpenChange={(open) => !open && setConfirming(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle className="break-words">
              {kept.kind === 'one'
                ? t('settings.security.sessions.endConfirm', { device: deviceName(kept.session) })
                : t('settings.security.signIns.endOthersConfirm')}
            </AlertDialogTitle>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction variant="destructive" onClick={() => void handleConfirm()}>
              {t('settings.security.signIns.signOut')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </SettingsGroup>
  )
}
