/**
 * Settings → Signatures (specs/021 US4, research R7): the person's named signatures. Each
 * account picks its defaults in Settings → Accounts; compose swaps between them.
 */
import { useState } from 'react'
import { PlusIcon } from 'lucide-react'
import { SignatureEditor } from '@/components/signature-editor'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { useSignatures } from '@/hooks/use-signatures'

/** As many as the backend keeps (contracts/compose-api.md). */
const MAX_SIGNATURES = 20

export function SignaturesSettingsSection() {
  const { data, error, refetch } = useSignatures()
  // A new, unsaved signature's editor, keyed so a second "New" starts empty.
  const [draftKey, setDraftKey] = useState<number | null>(null)

  return (
    <div className="flex flex-col gap-4">
      <header className="flex flex-col gap-0.5">
        <h2 className="text-lg font-semibold">Signatures</h2>
        <p className="text-xs text-muted-foreground">Choose each account&apos;s defaults in Accounts.</p>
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
          {data.map((signature) => (
            <SignatureEditor key={signature.id} signature={signature} onSaved={refetch} onRemoved={refetch} />
          ))}
          {draftKey !== null && (
            <SignatureEditor
              key={`new-${draftKey}`}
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
