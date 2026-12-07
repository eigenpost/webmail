/**
 * A filter script written in another app, shown as its text and nothing more. Eigenpost edits only
 * its own rules; another app's script is that app's to change, so there is no save here.
 */
import { useEffect, useId, useState } from 'react'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { Textarea } from '@eigenpost/ui/components/textarea'
import { ApiError, getScript } from '@/lib/api'
import { useT } from '@/i18n'

export interface FilterScriptViewerProps {
  accountId: string
  name: string
}

type Loaded = { for: string; content: string } | { for: string; error: ApiError }

export function FilterScriptViewer({ accountId, name }: FilterScriptViewerProps) {
  const t = useT()
  const id = useId()
  const key = `${accountId}\n${name}`
  const [loaded, setLoaded] = useState<Loaded | null>(null)

  useEffect(() => {
    // A reply for a script no longer shown is dropped.
    let cancelled = false
    getScript(accountId, name)
      .then((script) => {
        if (!cancelled) setLoaded({ for: key, content: script.content })
      })
      .catch((err: unknown) => {
        if (cancelled) return
        setLoaded({
          for: key,
          error: err instanceof ApiError ? err : new ApiError({ status: 0, code: undefined, message: String(err) }),
        })
      })
    return () => {
      cancelled = true
    }
  }, [accountId, name, key])

  const current = loaded?.for === key ? loaded : null

  if (current === null) {
    return (
      <div role="status">
        <span className="sr-only">{t('common.loading')}</span>
        <Skeleton className="h-80 rounded-lg" />
      </div>
    )
  }
  if ('error' in current) {
    return (
      <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
        {current.error.message || t('settings.filters.loadFailed')}
      </div>
    )
  }
  return (
    <>
      <label htmlFor={id} className="sr-only">
        {name}
      </label>
      {/* Sieve is code, written left to right whatever the page's direction. */}
      <Textarea id={id} dir="ltr" readOnly className="max-h-[60vh] min-h-80 font-mono text-xs" value={current.content} />
    </>
  )
}
