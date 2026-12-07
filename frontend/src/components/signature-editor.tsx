/**
 * One signature in Settings → Signatures: a name and the
 * compose editor's formatting plus pictures, saved with Save. At most 512 KiB of HTML,
 * pictures included (bytes, as the backend counts them).
 */
import { lazy, Suspense, useId, useState } from 'react'
import { EditorBoundary } from '@/components/compose/editor-boundary'
import { Button } from '@eigenpost/ui/components/button'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { useT } from '@/i18n'
import { ApiError, createSignature, updateSignature } from '@/lib/api'
import type { Signature } from '@eigenpost/api/types'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { useOfflineReason } from '@/context/connection-context'

const RichEditor = lazy(() => import('@/components/compose/rich-editor'))

const MAX_SIGNATURE_BYTES = 512 * 1024
const MAX_NAME = 64

export interface SignatureEditorProps {
  /** The saved signature; none for a new one. */
  signature?: Signature
  onSaved: (signature: Signature) => void
  /** Delete on a saved signature: the section hides it and offers Undo before deleting. */
  onDelete: (signature: Signature) => void
  /** Delete on a new signature that was never saved. */
  onRemoved: () => void
}

export function SignatureEditor({ signature, onSaved, onDelete, onRemoved }: SignatureEditorProps) {
  const notify = useNotify()
  const t = useT()
  const offlineReason = useOfflineReason()
  const id = useId()
  const [saved, setSaved] = useState({ name: signature?.name ?? '', html: signature?.html ?? '' })
  const [name, setName] = useState(saved.name)
  const [html, setHtml] = useState(saved.html)
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [toolbarHost, setToolbarHost] = useState<HTMLDivElement | null>(null)
  const trimmed = name.trim()
  const changed = signature === undefined || trimmed !== saved.name || html !== saved.html

  async function save() {
    if (!changed || busy || trimmed === '') return
    if (new TextEncoder().encode(html).length > MAX_SIGNATURE_BYTES) {
      setError(t('compose.signature.tooLong'))
      return
    }
    setBusy(true)
    try {
      const next = { name: trimmed, html }
      const result = signature === undefined ? await createSignature(next) : await updateSignature(signature.id, next)
      setSaved({ name: result.name, html: result.html })
      setName(result.name)
      onSaved(result)
    } catch (err) {
      if (err instanceof ApiError && (err.status === 400 || err.status === 413)) setError(t('compose.signature.tooLong'))
      else {
        console.warn('signature not saved', err)
        notify({ tone: 'danger', text: t('compose.signature.notSaved') })
      }
    } finally {
      setBusy(false)
    }
  }

  function remove() {
    if (signature === undefined) onRemoved()
    else onDelete(signature)
  }

  return (
    // No card of its own: the editor box is the field, so it isn't a box inside a box.
    <div className="flex w-full flex-col gap-2 py-4 first:pt-0 last:pb-0">
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${id}-name`}>{t('compose.signature.name')}</Label>
        <Input
          id={`${id}-name`}
          value={name}
          maxLength={MAX_NAME}
          disabled={busy}
          onChange={(event) => setName(event.target.value)}
          className="max-w-64"
        />
      </div>
      <div className="rounded-lg border focus-within:border-ring focus-within:ring-2 focus-within:ring-ring">
        <div className="max-h-72 overflow-y-auto p-3">
          <EditorBoundary>
            <Suspense fallback={<div className="min-h-16" />}>
              <RichEditor
                label={trimmed ? t('compose.signature.labelNamed', { name: trimmed }) : t('compose.signature.label')}
                minHeight="small"
                initialHtml={saved.html}
                onChange={(next) => {
                  setHtml(next)
                  setError(null)
                }}
                editable={!busy}
                toolbarHost={toolbarHost}
                pictures={{ onError: setError }}
              />
            </Suspense>
          </EditorBoundary>
        </div>
        <div className="@container flex items-center gap-1 border-t p-1.5">
          <div ref={setToolbarHost} className="flex min-w-0 items-center" />
          <UnavailableIf reason={offlineReason}>
            <Button
              type="button"
              size="sm"
              className="ms-auto"
              disabled={!changed || busy || trimmed === ''}
              onClick={() => void save()}
            >
              {t('common.save')}
            </Button>
          </UnavailableIf>
        </div>
      </div>
      {error && (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}
      {/* Away from Save, and styled as what it does. */}
      <Button
        type="button"
        variant="ghost"
        size="sm"
        disabled={busy}
        onClick={remove}
        className="self-start text-destructive hover:text-destructive"
      >
        {t('common.delete')}
      </Button>
    </div>
  )
}
