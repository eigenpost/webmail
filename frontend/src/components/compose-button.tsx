/**
 * `ComposeButton` is a small trigger (mailbox header placement) that owns the
 * `ComposeDialog`'s open/closed state.
 */
import { useState } from 'react'
import { Button } from '@/components/ui/button'
import { ComposeDialog } from '@/components/compose-dialog'

export interface ComposeButtonProps {
  accountId: string
}

export function ComposeButton({ accountId }: ComposeButtonProps) {
  const [open, setOpen] = useState(false)

  return (
    <>
      <Button type="button" onClick={() => setOpen(true)}>
        Compose
      </Button>
      <ComposeDialog accountId={accountId} open={open} onOpenChange={setOpen} />
    </>
  )
}
