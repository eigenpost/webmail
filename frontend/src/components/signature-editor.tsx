/**
 * An account's signature in Settings → Accounts (specs/021 US4, research R7): the
 * compose editor's formatting, saved with Save or when the editor loses focus. Up to
 * 10,000 characters (code points, as the backend counts them).
 */
import { lazy, Suspense, useState } from 'react'
import { Button } from '@/components/ui/button'
import { useNotify } from '@/context/notify-context'
import { ApiError, setSignature } from '@/lib/api'
import type { AccountListItem } from '@/lib/api-types'

const RichEditor = lazy(() => import('@/components/compose/rich-editor'))

const MAX_SIGNATURE = 10_000

/** An empty editor's HTML, stored as no signature. */
function isEmpty(html: string): boolean {
  return new DOMParser().parseFromString(html, 'text/html').body.textContent?.trim() === ''
}

export function SignatureEditor({ account, onSaved }: { account: AccountListItem; onSaved: () => void }) {
  const notify = useNotify()
  const [saved, setSaved] = useState(account.signatureHtml ?? '')
  const [html, setHtml] = useState(saved)
  const [tooLong, setTooLong] = useState(false)
  const [saving, setSaving] = useState(false)
  const [toolbarHost, setToolbarHost] = useState<HTMLDivElement | null>(null)
  const changed = html !== saved

  async function save() {
    if (!changed || saving) return
    if ([...html].length > MAX_SIGNATURE) {
      setTooLong(true)
      return
    }
    setSaving(true)
    try {
      const value = isEmpty(html) ? null : html
      await setSignature(account.id, value)
      setSaved(html)
      onSaved()
    } catch (err) {
      if (err instanceof ApiError && err.status === 422) setTooLong(true)
      else notify({ tone: 'danger', text: 'Signature not saved' })
    } finally {
      setSaving(false)
    }
  }

  return (
    <div className="flex w-full flex-col gap-2">
      <div>
        <p className="text-sm font-medium">
          Signature
        </p>
        <p className="text-sm text-muted-foreground">Added to new messages, replies and forwards.</p>
      </div>
      <div className="rounded-lg border focus-within:border-ring focus-within:ring-3 focus-within:ring-ring">
        <div className="max-h-48 overflow-y-auto p-3">
          <Suspense fallback={<div className="min-h-16" />}>
            <RichEditor
              label="Signature"
              minHeight="small"
              initialHtml={saved}
              onChange={(next) => {
                setHtml(next)
                setTooLong(false)
              }}
              onBlur={() => void save()}
              editable={!saving}
              toolbarHost={toolbarHost}
            />
          </Suspense>
        </div>
        <div className="@container flex items-center gap-1 border-t p-1.5">
          <div ref={setToolbarHost} className="flex min-w-0 items-center" />
          <Button type="button" size="sm" className="ml-auto" disabled={!changed || saving} onClick={() => void save()}>
            Save
          </Button>
        </div>
      </div>
      {tooLong && (
        <p role="alert" className="text-sm text-destructive">
          Signature is too long
        </p>
      )}
    </div>
  )
}
