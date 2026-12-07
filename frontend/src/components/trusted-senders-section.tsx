/**
 * Settings → Trusted senders: the addresses whose mail loads remote
 * content at once, each with Remove. The list comes from `TrustedSendersProvider`.
 */
import { useState } from 'react'
import { CopyIcon, XIcon } from 'lucide-react'
import { ActionMenu } from '@/components/action-menu'
import { Button } from '@eigenpost/ui/components/button'
import { useCopyText } from '@eigenpost/ui/hooks/use-copy-text'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { useTrustedSenders } from '@/context/trusted-senders-context'
import { useT } from '@/i18n'

export function TrustedSendersSection() {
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
    <div className="flex flex-col gap-4">
      <header className="flex flex-col gap-0.5">
        <h2 className="text-lg font-semibold">{t('settings.section.trustedSenders')}</h2>
        <p className="text-xs text-muted-foreground">
          {t('settings.trustedSenders.description')}
        </p>
      </header>

      {state.status === 'loading' && (
        <div className="flex max-w-lg flex-col gap-1" role="status">
          <span className="sr-only">{t('settings.trustedSenders.loading')}</span>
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
          <span className="flex-1">{t('settings.trustedSenders.loadFailed')}</span>
          <Button type="button" variant="outline" size="sm" onClick={reload}>
            {t('settings.shared.retry')}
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
            <li className="flex items-center gap-1.5 rounded-lg border p-3 text-sm">
              <span className="min-w-0 flex-1 break-all">{sender.address}</span>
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
          {state.senders.length === 0 && <li className="text-sm text-muted-foreground">{t('settings.trustedSenders.none')}</li>}
        </ul>
      )}
    </div>
  )
}
