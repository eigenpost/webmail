/** Copy to the clipboard, saying so: Copy address in every menu that offers it. */
import { useContext } from 'react'
import { NotifyContext } from '@/context/notify-context'
import { t } from '@/i18n'

export function useCopyText(): (text: string) => Promise<void> {
  const notify = useContext(NotifyContext)
  return async (text) => {
    try {
      await navigator.clipboard.writeText(text)
      notify?.({ tone: 'neutral', text: t('shell.copyText.copied') })
    } catch (err) {
      console.warn('Copying failed', err)
      notify?.({ tone: 'danger', text: t('shell.copyText.failed') })
    }
  }
}
