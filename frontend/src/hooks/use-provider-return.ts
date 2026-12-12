/**
 * A Google or Microsoft sign-in comes back to Settings with `?done=` or `?error=`: said once, then
 * dropped from the address.
 */
import { useEffect, useRef } from 'react'
import { useSearchParams } from 'react-router'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { providerErrorText } from '@eigenpost/session/provider-sign-in'
import { useT } from '@/i18n'

/** Tells, once, how a provider flow came back (`?done=` / `?error=`), then drops it from the address. */
export function useProviderReturn() {
  const t = useT()
  const notify = useNotify()
  const [searchParams, setSearchParams] = useSearchParams()
  const done = searchParams.get('done')
  const error = searchParams.get('error')
  // Strict mode runs the effect twice before the address changes; the message goes out once.
  const told = useRef<string | null>(null)

  useEffect(() => {
    if (done === null && error === null) return
    const key = `${done ?? ''}|${error ?? ''}`
    if (told.current !== key) {
      told.current = key
      if (error !== null) {
        const text = providerErrorText(error)
        if (text !== null) notify({ tone: 'danger', text })
      } else if (done === 'add') {
        notify({ tone: 'success', text: t('settings.accounts.done.add') })
      } else if (done === 'reauth') {
        notify({ tone: 'success', text: t('settings.accounts.done.reauth') })
      } else if (done === 'switch') {
        notify({ tone: 'success', text: t('settings.accounts.done.switch') })
      }
    }
    setSearchParams(
      (params) => {
        const next = new URLSearchParams(params)
        next.delete('done')
        next.delete('error')
        next.delete('signInAt')
        return next
      },
      { replace: true },
    )
  }, [done, error, notify, setSearchParams, t])
}
