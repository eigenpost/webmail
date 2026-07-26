/**
 * `FiltersButton` is a small trigger (mailbox header placement) that owns the
 * `FiltersPanel`'s open/closed state, mirroring `ComposeButton`.
 *
 * Per plan.md's amendment constraint, `sieve_not_configured` is an entry-point-level
 * affordance, not a panel-level error: when `useSieveScripts` reports that status for
 * this account, this component renders nothing at all (not a disabled button) so an
 * account without Sieve never shows a broken-looking entry point.
 */
import { useState } from 'react'
import { Button } from '@/components/ui/button'
import { FiltersPanel } from '@/components/filters-panel'
import { useSieveScripts } from '@/hooks/use-sieve-scripts'

export interface FiltersButtonProps {
  accountId: string
}

export function FiltersButton({ accountId }: FiltersButtonProps) {
  const [open, setOpen] = useState(false)
  const { status } = useSieveScripts(accountId)

  if (status === 'not-configured') {
    return null
  }

  return (
    <>
      <Button type="button" variant="outline" onClick={() => setOpen(true)}>
        Filters
      </Button>
      <FiltersPanel accountId={accountId} open={open} onOpenChange={setOpen} />
    </>
  )
}
