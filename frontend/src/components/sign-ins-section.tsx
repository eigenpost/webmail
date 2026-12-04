/**
 * Settings → Security → Sign-ins: this user's sign-ins of the last 30 days, newest first, so a
 * stranger's shows; and Sign out everywhere else, which ends every session but this one.
 */
import { useCallback, useEffect, useState, type ReactNode } from 'react'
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
import { Skeleton } from '@imapio/ui/components/skeleton'
import { UnavailableIf } from '@imapio/ui/components/unavailable'
import { useNotify } from '@imapio/ui/lib/notify'
import { cn } from '@imapio/ui/lib/utils'
import { formatFullDate, formatMessageDate } from '@imapio/i18n/format-date'
import type { MySignIn } from '@imapio/api/types'
import { ApiError, endOtherSessions, listMySignIns } from '@/lib/api'
import { useOfflineReason } from '@/context/connection-context'
import { useClock } from '@/hooks/use-clock'
import { useT } from '@/i18n'

/** A short state word in a tinted pill; the word carries it, not the colour. */
function Tag({ tone, children }: { tone: 'bad' | 'neutral'; children: ReactNode }) {
  return (
    <span
      className={cn(
        'inline-flex w-fit shrink-0 items-center rounded-md px-1.5 py-0.5 text-xs font-medium whitespace-nowrap',
        tone === 'bad' ? 'bg-destructive/10 text-destructive' : 'bg-muted text-muted-foreground',
      )}
    >
      {children}
    </span>
  )
}

/**
 * Whether another session may still be open. Sessions aren't listed, only sign-ins, so this is
 * `false` only when it is known: this session's sign-in is listed and no other succeeded. A
 * session from before sign-ins were kept leaves no row, and then the action stays offered.
 */
function mayHaveOtherSessions(signIns: readonly MySignIn[]): boolean {
  if (!signIns.some((signIn) => signIn.current)) return true
  return signIns.some((signIn) => signIn.result === 'ok' && !signIn.current)
}

export function SignInsSection() {
  const t = useT()
  const notify = useNotify()
  const clock = useClock()
  const offlineReason = useOfflineReason()
  const [signIns, setSignIns] = useState<MySignIn[] | null>(null)
  const [error, setError] = useState<string | null>(null)
  // Set once Sign out everywhere else has run here: nothing else is open now.
  const [endedOthers, setEndedOthers] = useState(false)
  const [confirming, setConfirming] = useState(false)
  const [ending, setEnding] = useState(false)

  const load = useCallback(() => {
    setError(null)
    listMySignIns()
      .then(setSignIns)
      .catch((err: unknown) => {
        setError(err instanceof ApiError && err.message ? err.message : t('settings.security.signIns.loadFailed'))
      })
  }, [t])

  useEffect(load, [load])

  async function handleEndOthers() {
    const startedAt = Date.now()
    setConfirming(false)
    setEnding(true)
    try {
      const ended = await endOtherSessions()
      setEndedOthers(true)
      notify({ tone: 'success', text: t('settings.security.signIns.ended', { count: ended }), startedAt })
    } catch (err) {
      notify({
        tone: 'danger',
        text: err instanceof ApiError && err.message ? err.message : t('settings.security.signIns.endFailed'),
        startedAt,
      })
    } finally {
      setEnding(false)
    }
  }

  const noOthers = endedOthers || (signIns !== null && !mayHaveOtherSessions(signIns))
  const unavailableReason = offlineReason ?? (noOthers ? t('settings.security.signIns.noOthers') : undefined)

  return (
    <section className="flex max-w-2xl flex-col gap-3" aria-labelledby="security-sign-ins">
      <h3 id="security-sign-ins" className="mt-4 text-base font-semibold">
        {t('settings.security.signIns.title')}
      </h3>

      {error !== null && (
        <div role="alert" className="flex flex-wrap items-center gap-2 text-sm text-destructive">
          <span>{error}</span>
          <Button type="button" variant="outline" size="xs" onClick={load}>
            {t('settings.shared.retry')}
          </Button>
        </div>
      )}

      {signIns === null && error === null && (
        <div role="status">
          <span className="sr-only">{t('settings.security.signIns.loading')}</span>
          <Skeleton className="h-32 w-full rounded-lg" />
        </div>
      )}

      {signIns !== null && signIns.length === 0 && (
        <p className="text-sm text-muted-foreground">{t('settings.security.signIns.none')}</p>
      )}

      {signIns !== null && signIns.length > 0 && (
        <ul className="flex flex-col divide-y rounded-lg border">
          {signIns.map((signIn, index) => (
            <li
              key={`${signIn.at}-${index}`}
              className="flex flex-col gap-1 px-4 py-3 sm:flex-row sm:items-center sm:justify-between sm:gap-4"
            >
              <div className="flex min-w-0 flex-col gap-0.5">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="text-sm font-medium">{signIn.device || t('settings.security.signIns.unknownDevice')}</span>
                  {signIn.current && <Tag tone="neutral">{t('settings.security.signIns.thisDevice')}</Tag>}
                  {signIn.result === 'wrong_password' && <Tag tone="bad">{t('settings.security.signIns.wrongPassword')}</Tag>}
                  {signIn.result === 'two_factor_failed' && (
                    <Tag tone="bad">{t('settings.security.signIns.twoFactorFailed')}</Tag>
                  )}
                </div>
                <span className="text-xs break-all text-muted-foreground tabular-nums">{signIn.clientAddress}</span>
              </div>
              <time
                dateTime={signIn.at}
                title={formatFullDate(signIn.at, undefined, clock)}
                className="shrink-0 text-xs text-muted-foreground tabular-nums"
              >
                {formatMessageDate(signIn.at, undefined, undefined, clock)}
              </time>
            </li>
          ))}
        </ul>
      )}

      <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <UnavailableIf reason={unavailableReason}>
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={ending}
            focusableWhenDisabled
            onClick={() => setConfirming(true)}
          >
            {t('settings.security.signIns.endOthers')}
          </Button>
        </UnavailableIf>
        {unavailableReason !== undefined && (
          <p aria-hidden="true" className="text-xs text-muted-foreground">
            {unavailableReason}
          </p>
        )}
      </div>

      <AlertDialog open={confirming} onOpenChange={setConfirming}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t('settings.security.signIns.endOthersConfirm')}</AlertDialogTitle>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction onClick={() => void handleEndOthers()}>{t('settings.security.signIns.signOut')}</AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </section>
  )
}
