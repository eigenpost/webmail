/**
 * Settings → Trusted senders: the addresses whose mail loads remote
 * content at once, each with Remove. The list comes from `TrustedSendersProvider`.
 */
import { useState } from 'react'
import { CopyIcon, XIcon } from 'lucide-react'
import { ActionMenu } from '@/components/action-menu'
import { Button } from '@/components/ui/button'
import { useCopyText } from '@/hooks/use-copy-text'
import { Skeleton } from '@/components/ui/skeleton'
import { useTrustedSenders } from '@/context/trusted-senders-context'

export function TrustedSendersSection() {
  const { state, reload, untrust } = useTrustedSenders()
  const [removing, setRemoving] = useState<string | null>(null)
  const copyAddress = useCopyText()
  const [removeError, setRemoveError] = useState<string | null>(null)

  async function handleRemove(address: string) {
    setRemoving(address)
    setRemoveError(null)
    try {
      await untrust(address)
    } catch (err) {
      console.warn('Removing trusted sender failed', err)
      setRemoveError(`Couldn't remove ${address}`)
    } finally {
      setRemoving(null)
    }
  }

  return (
    <div className="flex flex-col gap-4">
      <header className="flex flex-col gap-0.5">
        <h2 className="text-lg font-semibold">Trusted senders</h2>
        <p className="text-xs text-muted-foreground">
          Senders whose remote images always load. Add one from a message&apos;s &quot;Remote images hidden&quot; bar.
        </p>
      </header>

      {state.status === 'loading' && (
        <div className="flex max-w-lg flex-col gap-1" role="status">
          <span className="sr-only">Loading trusted senders…</span>
          {Array.from({ length: 2 }).map((_, i) => (
            <Skeleton key={i} className="h-11 rounded-lg" />
          ))}
        </div>
      )}

      {state.status === 'error' && (
        <div
          role="alert"
          className="flex max-w-lg items-center gap-3 rounded-lg bg-destructive/10 p-3 text-sm text-destructive"
        >
          <span className="flex-1">Couldn't load trusted senders</span>
          <Button type="button" variant="outline" size="sm" onClick={reload}>
            Retry
          </Button>
        </div>
      )}

      {removeError && (
        <div role="alert" className="max-w-lg rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
          {removeError}
        </div>
      )}

      {state.status === 'ready' && (
        <ul className="flex max-w-lg flex-col gap-1">
          {state.senders.map((sender) => (
            <ActionMenu
              key={sender.address}
              groups={[
                [{ id: 'copy', label: 'Copy address', icon: <CopyIcon />, run: () => void copyAddress(sender.address) }],
                [
                  {
                    id: 'remove',
                    label: 'Remove',
                    icon: <XIcon />,
                    disabled: removing === sender.address,
                    run: () => void handleRemove(sender.address),
                  },
                ],
              ]}
            >
            <li className="flex items-center gap-1.5 rounded-lg border p-3 text-sm">
              <span className="min-w-0 flex-1 break-all">{sender.address}</span>
              <Button
                type="button"
                variant="ghost"
                size="sm"
                aria-label={`Remove ${sender.address}`}
                disabled={removing === sender.address}
                onClick={() => void handleRemove(sender.address)}
              >
                Remove
              </Button>
            </li>
            </ActionMenu>
          ))}
          {state.senders.length === 0 && <li className="text-sm text-muted-foreground">No trusted senders.</li>}
        </ul>
      )}
    </div>
  )
}
