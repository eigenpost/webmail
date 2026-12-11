/**
 * The trusted senders, whose mail loads remote content at once, each with Remove: opened in place
 * under Remote images in Settings → Reading. The list comes from `TrustedSendersProvider`.
 */
import { useState } from 'react'
import { CopyIcon, XIcon } from 'lucide-react'
import { ActionMenu } from '@/components/action-menu'
import { Button } from '@eigenpost/ui/components/button'
import { useCopyText } from '@eigenpost/ui/hooks/use-copy-text'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { useTrustedSenders } from '@/context/trusted-senders-context'
import { useT } from '@/i18n'

export function TrustedSendersList() {
  const t = useT()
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
      setRemoveError(t('settings.trustedSenders.removeFailed', { address }))
    } finally {
      setRemoving(null)
    }
  }

  return (
    <div className="flex flex-col border-t">
      {state.status === 'loading' && (
        <div className="flex flex-col gap-1 p-4" role="status">
          <span className="sr-only">{t('settings.trustedSenders.loading')}</span>
          <Skeleton className="h-8 rounded-lg" />
        </div>
      )}

      {state.status === 'error' && (
        <div role="alert" className="flex items-center gap-3 px-4 py-3 text-sm text-destructive">
          <span className="flex-1">{t('settings.trustedSenders.loadFailed')}</span>
          <Button type="button" variant="outline" size="sm" onClick={reload}>
            {t('settings.shared.retry')}
          </Button>
        </div>
      )}

      {removeError && (
        <p role="alert" className="px-4 pt-3 text-sm text-destructive">
          {removeError}
        </p>
      )}

      {state.status === 'ready' && (
        <ul className="flex flex-col divide-y">
          {state.senders.map((sender) => (
            <ActionMenu
              key={sender.address}
              groups={[
                [{ id: 'copy', label: t('settings.shared.copyAddress'), icon: <CopyIcon />, run: () => void copyAddress(sender.address) }],
                [
                  {
                    id: 'remove',
                    label: t('settings.trustedSenders.remove'),
                    icon: <XIcon />,
                    disabled: removing === sender.address,
                    run: () => void handleRemove(sender.address),
                  },
                ],
              ]}
            >
              <li className="flex min-h-11 items-center gap-2 py-1.5 ps-8 pe-3 text-sm">
                <span className="min-w-0 flex-1 wrap-anywhere">{sender.address}</span>
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  aria-label={t('settings.trustedSenders.removeNamed', { address: sender.address })}
                  disabled={removing === sender.address}
                  onClick={() => void handleRemove(sender.address)}
                >
                  {t('settings.trustedSenders.remove')}
                </Button>
              </li>
            </ActionMenu>
          ))}
          {state.senders.length === 0 && <li className="px-4 py-3 text-sm text-muted-foreground">{t('settings.trustedSenders.none')}</li>}
        </ul>
      )}
    </div>
  )
}
