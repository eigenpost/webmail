/**
 * An account's Junk (Settings → the account → Junk): how strict the bundled mail server's junk
 * filter is, whether it keeps a copy of the mail it refuses (in Refused: the Rejects folder, shown
 * inside Spam), and whether Refused is never emptied. Each change saves at once. Only the bundled
 * server has these settings; on any other the page stays, disabled, with that reason, so people
 * learn it exists.
 */
import { useEffect, useRef, useState } from 'react'
import { Button } from '@eigenpost/ui/components/button'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { useOffline, useOfflineReason } from '@/context/connection-context'
import { ChoiceRow, ROWS, SwitchRow } from '@/components/settings/rows'
import { ApiError, getJunkSettings, putJunkSettings } from '@/lib/api'
import type { JunkFilter, JunkSettings } from '@eigenpost/api/types'
import { useT, type TranslationKey } from '@/i18n'

const FILTERS: ReadonlyArray<{ value: JunkFilter; label: TranslationKey; detail: TranslationKey }> = [
  { value: 'off', label: 'settings.junk.off', detail: 'settings.junk.offDetail' },
  { value: 'normal', label: 'settings.junk.normal', detail: 'settings.junk.normalDetail' },
  { value: 'strict', label: 'settings.junk.strict', detail: 'settings.junk.strictDetail' },
]

/** One account's junk settings as loaded: the settings, the server isn't the bundled one, or a failure. */
type Loaded =
  | { for: string; kind: 'settings'; settings: JunkSettings }
  | { for: string; kind: 'unavailable' }
  | { for: string; kind: 'error'; message: string }

export function JunkSettingsSection({ accountId }: { accountId: string }) {
  const t = useT()
  const [loaded, setLoaded] = useState<Loaded | null>(null)
  const [version, setVersion] = useState(0)

  // Offline there's nothing to ask; coming back loads it again.
  const offline = useOffline()
  useEffect(() => {
    if (!accountId || offline) return
    let cancelled = false
    getJunkSettings(accountId)
      .then((settings) => {
        if (!cancelled) setLoaded({ for: accountId, kind: 'settings', settings })
      })
      .catch((err: unknown) => {
        if (cancelled) return
        if (err instanceof ApiError && err.code === 'needs_bundled_server') {
          setLoaded({ for: accountId, kind: 'unavailable' })
          return
        }
        setLoaded({ for: accountId, kind: 'error', message: err instanceof Error && err.message ? err.message : t('settings.junk.loadFailed') })
      })
    return () => {
      cancelled = true
    }
  }, [accountId, version, offline, t])

  const current = loaded !== null && loaded.for === accountId ? loaded : null

  return (
    <div className="flex flex-col gap-4">
      {current?.kind === 'error' && (
        <div role="alert" className="flex flex-wrap items-center gap-2 text-sm text-destructive">
          <span>{current.message}</span>
          <Button type="button" variant="outline" size="xs" onClick={() => setVersion((v) => v + 1)}>
            {t('settings.shared.retry')}
          </Button>
        </div>
      )}

      {current === null && (
        <div className="flex flex-col gap-2" role="status">
          <span className="sr-only">{t('settings.junk.loading')}</span>
          <Skeleton className="h-44 rounded-xl" />
        </div>
      )}

      {current?.kind === 'unavailable' && (
        <JunkForm key={accountId} accountId={accountId} initial={null} unavailableReason={t('settings.junk.needsBundled')} />
      )}

      {current?.kind === 'settings' && (
        <JunkForm
          key={accountId}
          accountId={accountId}
          initial={current.settings}
          onSaved={(settings) => setLoaded({ for: accountId, kind: 'settings', settings })}
        />
      )}
    </div>
  )
}

/** What a first change starts from when the server has nothing yet. */
const NOTHING_CHOSEN: JunkSettings = { filter: 'normal', keepRefused: false, keepRejects: false }

interface JunkFormProps {
  accountId: string
  /** `null` when the account has no junk settings here: nothing is chosen. */
  initial: JunkSettings | null
  onSaved?: (settings: JunkSettings) => void
  /** Set when the account isn't on the bundled server: every control is off, for this reason. */
  unavailableReason?: string
}

/** Each change saves at once; a refused one goes back and says why. */
function JunkForm({ accountId, initial, onSaved, unavailableReason }: JunkFormProps) {
  const t = useT()
  const notify = useNotify()
  const offlineReason = useOfflineReason()
  const [shown, setShown] = useState<JunkSettings | null>(initial)
  // What the server holds, and the saves in flight, one after another.
  const confirmed = useRef(initial)
  const queue = useRef<Promise<void>>(Promise.resolve())
  const latest = useRef(0)
  const reason = unavailableReason ?? offlineReason
  const off = reason !== undefined

  function change(patch: Partial<JunkSettings>) {
    const base = shown ?? NOTHING_CHOSEN
    const next = { ...base, ...patch }
    // Without copies the server ignores Never empty and reads it as off, so it is sent so.
    if (!next.keepRefused) next.keepRejects = false
    setShown(next)
    const seq = ++latest.current
    queue.current = queue.current.then(async () => {
      try {
        await putJunkSettings(accountId, next)
        confirmed.current = next
        onSaved?.(next)
      } catch (err) {
        if (seq === latest.current) setShown(confirmed.current)
        notify({
          tone: 'danger',
          text:
            err instanceof ApiError && err.code === 'needs_bundled_server'
              ? t('settings.junk.needsBundled')
              : err instanceof ApiError && err.message
                ? err.message
                : t('settings.junk.notSaved'),
        })
      }
    })
  }

  const filter = shown?.filter ?? null
  const chosen = FILTERS.find((option) => option.value === filter)

  return (
    <div className="flex flex-col gap-3">
      {unavailableReason !== undefined && <p className="text-sm text-muted-foreground">{unavailableReason}</p>}
      <div className={ROWS}>
        <ChoiceRow
          label={t('settings.junk.question')}
          description={chosen === undefined ? undefined : t(chosen.detail)}
          choices={FILTERS.map((option) => ({ value: option.value, label: t(option.label) }))}
          value={filter}
          disabled={off}
          onChange={(value) => change({ filter: value })}
        />
        <SwitchRow
          label={t('settings.junk.keepRefused')}
          checked={shown?.keepRefused ?? false}
          disabled={off}
          onChange={(on) => change({ keepRefused: on })}
        />
        <SwitchRow
          label={t('settings.junk.keepRejects')}
          checked={shown?.keepRejects ?? false}
          disabled={off}
          reason={!off && !(shown?.keepRefused ?? false) ? t('settings.junk.noCopies') : undefined}
          onChange={(on) => change({ keepRejects: on })}
        />
      </div>
    </div>
  )
}
