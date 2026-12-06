/** Copy to the clipboard, saying so: Copy address in every menu that offers it. Resolves to
 * whether the text reached the clipboard, for a screen that must know it was copied. */
import { useContext } from 'react'
import { NotifyContext } from '../lib/notify'
import { t } from '@eigenpost/i18n'

export function useCopyText(): (text: string) => Promise<boolean> {
  const notify = useContext(NotifyContext)
  return async (text) => {
    try {
      await navigator.clipboard.writeText(text)
      notify?.({ tone: 'neutral', text: t('shell.copyText.copied') })
      return true
    } catch (err) {
      console.warn('Copying failed', err)
      notify?.({ tone: 'danger', text: t('shell.copyText.failed') })
      return false
    }
  }
}
