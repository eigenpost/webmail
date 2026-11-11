/** Copy to the clipboard, saying so: Copy address in every menu that offers it. */
import { useContext } from 'react'
import { NotifyContext } from '@/context/notify-context'

export function useCopyText(): (text: string) => Promise<void> {
  const notify = useContext(NotifyContext)
  return async (text) => {
    try {
      await navigator.clipboard.writeText(text)
      notify?.({ tone: 'neutral', text: 'Copied' })
    } catch (err) {
      console.warn('Copying failed', err)
      notify?.({ tone: 'danger', text: "Couldn't copy" })
    }
  }
}
