/**
 * Settings → Security → Sign-ins: this user's sign-ins of the last 30 days, newest first, so a
 * stranger's shows. Ending sessions lives in the Signed in list above.
 */
import { useCallback, useEffect, useState } from 'react'
import { Button } from '@eigenpost/ui/components/button'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { StatusBadge } from '@eigenpost/ui/components/status-badge'
import { formatFullDate, formatMessageDate } from '@eigenpost/i18n/format-date'
import type { MySignIn } from '@eigenpost/api/types'
import { ApiError, listMySignIns } from '@/lib/api'
import { useClock } from '@/hooks/use-clock'
import { useT } from '@/i18n'

export function SignInsSection() {
  const t = useT()
  const clock = useClock()
  const [signIns, setSignIns] = useState<MySignIn[] | null>(null)
  const [error, setError] = useState<string | null>(null)

  const load = useCallback(() => {
    setError(null)
    listMySignIns()
      .then(setSignIns)
      .catch((err: unknown) => {
        setError(err instanceof ApiError && err.message ? err.message : t('settings.security.signIns.loadFailed'))
      })
  }, [t])

  useEffect(load, [load])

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
                  {signIn.current && <StatusBadge tone="neutral">{t('settings.security.signIns.thisDevice')}</StatusBadge>}
                  {signIn.result === 'wrong_password' && <StatusBadge tone="bad">{t('settings.security.signIns.wrongPassword')}</StatusBadge>}
                  {signIn.result === 'two_factor_failed' && (
                    <StatusBadge tone="bad">{t('settings.security.signIns.twoFactorFailed')}</StatusBadge>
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
    </section>
  )
}
