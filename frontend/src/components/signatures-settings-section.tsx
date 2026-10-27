/**
 * Settings → Signatures (specs/021 US4, research R7): the person's named signatures. Each
 * account picks its defaults in Settings → Accounts; compose swaps between them.
 */
import { useState } from 'react'
import { PlusIcon } from 'lucide-react'
import { Link } from 'react-router'
import { SignatureEditor } from '@/components/signature-editor'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { DEFAULT_NOTICE_MS, useNotify } from '@/context/notify-context'
import { useSignatures } from '@/hooks/use-signatures'
import { deleteSignature } from '@/lib/api'
import type { Signature } from '@/lib/api-types'

/** As many as the backend keeps (contracts/compose-api.md). */
const MAX_SIGNATURES = 20

export function SignaturesSettingsSection() {
  const { data, error, refetch } = useSignatures()
  const notify = useNotify()
  // A new, unsaved signature's editor, keyed so a second "New" starts empty.
  const [draftKey, setDraftKey] = useState<number | null>(null)
  // Deleted signatures, hidden while their Undo shows; deleted when it has passed.
  const [hidden, setHidden] = useState<ReadonlySet<string>>(() => new Set())

  function show(id: string) {
    setHidden((prev) => {
      const next = new Set(prev)
      next.delete(id)
      return next
    })
  }

  function handleDelete(signature: Signature) {
    setHidden((prev) => new Set(prev).add(signature.id))
    let undone = false
    const timer = window.setTimeout(() => {
      if (undone) return
      deleteSignature(signature.id)
        .then(() => refetch())
        .catch((err: unknown) => {
          console.warn('signature not deleted', err)
          show(signature.id)
          notify({ tone: 'danger', text: 'Signature not deleted' })
        })
    }, DEFAULT_NOTICE_MS)
    notify({
      tone: 'neutral',
      text: 'Signature deleted',
      duration: DEFAULT_NOTICE_MS,
      action: {
        label: 'Undo',
        onAction: () => {
          undone = true
          window.clearTimeout(timer)
          show(signature.id)
        },
      },
    })
  }

  return (
    <div className="flex flex-col gap-4">
      <header className="flex flex-col gap-0.5">
        <h2 className="text-lg font-semibold">Signatures</h2>
        <p className="text-xs text-muted-foreground">
          Choose each account&apos;s defaults in{' '}
          <Link to="/settings/accounts" className="underline underline-offset-2 hover:text-foreground">
            Accounts
          </Link>
          .
        </p>
      </header>

      {data === null && error === null && (
        <div className="flex max-w-2xl flex-col gap-2" role="status">
          <span className="sr-only">Loading signatures…</span>
          <Skeleton className="h-40 rounded-lg" />
        </div>
      )}

      {data === null && error !== null && (
        <div
          role="alert"
          className="flex max-w-2xl items-center gap-3 rounded-lg bg-destructive/10 p-3 text-sm text-destructive"
        >
          <span className="flex-1">Couldn&apos;t load signatures</span>
          <Button type="button" variant="outline" size="sm" onClick={refetch}>
            Retry
          </Button>
        </div>
      )}

      {data !== null && (
        <div className="flex max-w-2xl flex-col gap-3">
          <div className="flex flex-col divide-y">
            {data
              .filter((signature) => !hidden.has(signature.id))
              .map((signature) => (
                <SignatureEditor
                  key={signature.id}
                  signature={signature}
                  onSaved={refetch}
                  onDelete={handleDelete}
                  onRemoved={refetch}
                />
              ))}
          </div>
          {draftKey !== null && (
            <SignatureEditor
              key={`new-${draftKey}`}
              onDelete={() => setDraftKey(null)}
              onSaved={() => {
                setDraftKey(null)
                refetch()
              }}
              onRemoved={() => setDraftKey(null)}
            />
          )}
          {draftKey === null && data.length < MAX_SIGNATURES && (
            <Button type="button" variant="outline" size="sm" className="self-start" onClick={() => setDraftKey(Date.now())}>
              <PlusIcon />
              New signature
            </Button>
          )}
        </div>
      )}
    </div>
  )
}
