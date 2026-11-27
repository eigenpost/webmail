/**
 * `FilterEditor` is the raw-text editor for a single selected/new Sieve script.
 * Per research.md §15, the server is the sole validator: this component never
 * re-validates or reformats script content — a `script_rejected` failure's `message`
 * is rendered verbatim, exactly as the server sent it.
 */
import { useEffect, useId, useState } from 'react'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { Button } from '@/components/ui/button'
import { Textarea } from '@/components/ui/textarea'
import { ApiError, getScript } from '@/lib/api'
import { useT } from '@/i18n'
import { UnavailableIf } from '@/components/unavailable'
import { useOfflineReason } from '@/context/connection-context'

export interface FilterEditorProps {
  accountId: string
  /** The script's name; for a brand-new (not-yet-saved) script this is the name typed
   * into the "New script" input in `FiltersPanel`. */
  name: string
  /** True when `name` doesn't correspond to an existing script yet — skips the
   * `getScript` content fetch and starts from an empty body. */
  isNew: boolean
  /** Whether this script is the currently-active one, per the `FiltersPanel` list. */
  active: boolean
  /** The account's auto-reply is on; it lives in the active script. */
  autoReplyOn?: boolean
  onSave: (name: string, content: string) => Promise<void>
  onActivate: (name: string) => Promise<void>
  onDelete: (name: string) => Promise<void>
}

type LoadStatus = 'loading' | 'loaded' | 'error'
type OperationName = 'save' | 'activate' | 'delete'

export function FilterEditor({
  accountId,
  name,
  isNew,
  active,
  autoReplyOn = false,
  onSave,
  onActivate,
  onDelete,
}: FilterEditorProps) {
  const t = useT()
  const offlineReason = useOfflineReason()
  const [content, setContent] = useState('')
  const [loadStatus, setLoadStatus] = useState<LoadStatus>(isNew ? 'loaded' : 'loading')
  const [loadError, setLoadError] = useState<ApiError | null>(null)
  const [pendingOperation, setPendingOperation] = useState<OperationName | null>(null)
  const [confirmDelete, setConfirmDelete] = useState(false)
  const [operationError, setOperationError] = useState<ApiError | null>(null)
  const textareaId = useId()

  useEffect(() => {
    let cancelled = false

    if (isNew) {
      setContent('')
      setLoadStatus('loaded')
      setLoadError(null)
      return
    }

    setLoadStatus('loading')
    setLoadError(null)
    getScript(accountId, name)
      .then((script) => {
        if (cancelled) return
        setContent(script.content)
        setLoadStatus('loaded')
      })
      .catch((err: unknown) => {
        if (cancelled) return
        setLoadError(err instanceof ApiError ? err : new ApiError({ status: 0, code: undefined, message: String(err) }))
        setLoadStatus('error')
      })

    return () => {
      cancelled = true
    }
  }, [accountId, name, isNew])

  async function runOperation(operation: OperationName, action: () => Promise<void>) {
    setPendingOperation(operation)
    setOperationError(null)
    try {
      await action()
    } catch (err) {
      setOperationError(err instanceof ApiError ? err : new ApiError({ status: 0, code: undefined, message: String(err) }))
    } finally {
      setPendingOperation(null)
    }
  }

  const saving = pendingOperation === 'save'
  const activating = pendingOperation === 'activate'
  const deleting = pendingOperation === 'delete'
  const anyOperationInFlight = pendingOperation !== null

  return (
    <div className="flex flex-col gap-3">
      {loadStatus === 'error' && loadError && (
        <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
          {loadError.message}
        </div>
      )}

      {operationError && (
        <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
          {operationError.message}
        </div>
      )}

      <div className="flex flex-col gap-1.5">
        <label htmlFor={textareaId} className="text-sm font-medium break-all">
          {name}
          {active && autoReplyOn && (
            <span className="ms-2 rounded bg-primary/10 px-1.5 py-0.5 text-xs text-brand-text">{t('settings.filters.badge.autoReply')}</span>
          )}
          {active && <span className="ms-2 rounded bg-primary/10 px-1.5 py-0.5 text-xs text-brand-text">{t('settings.filters.badge.active')}</span>}
        </label>
        <Textarea
          id={textareaId}
          className="min-h-80 font-mono"
          value={content}
          onChange={(event) => setContent(event.target.value)}
          disabled={loadStatus === 'loading' || anyOperationInFlight}
        />
      </div>

      <div className="flex flex-wrap gap-2">
        <UnavailableIf reason={offlineReason}>
          <Button
            type="button"
            disabled={saving || loadStatus !== 'loaded'}
            onClick={() => runOperation('save', () => onSave(name, content))}
          >
            {saving ? t('settings.shared.saving') : t('common.save')}
          </Button>
        </UnavailableIf>
        <Button
          type="button"
          variant="secondary"
          // Focusable: on success this button, still focused, stays disabled.
          focusableWhenDisabled
          disabled={isNew || active || activating || anyOperationInFlight}
          onClick={() => runOperation('activate', () => onActivate(name))}
        >
          {activating ? t('settings.filters.activating') : t('settings.filters.activate')}
        </Button>
        <Button
          type="button"
          variant="destructive"
          // The server refuses to delete its active script (RFC 5804), and it holds the auto-reply.
          disabled={isNew || active || deleting || anyOperationInFlight}
          onClick={() => setConfirmDelete(true)}
        >
          {deleting ? t('settings.filters.deleting') : t('settings.shared.deleteEllipsis')}
        </Button>
      </div>

      <AlertDialog open={confirmDelete} onOpenChange={setConfirmDelete}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle className="break-all">{t('settings.shared.deleteConfirm', { name })}</AlertDialogTitle>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              onClick={() => {
                setConfirmDelete(false)
                runOperation('delete', () => onDelete(name))
              }}
            >
              {t('common.delete')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
}
