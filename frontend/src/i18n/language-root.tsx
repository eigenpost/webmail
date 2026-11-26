import { DirectionProvider } from '@base-ui/react/direction-provider'
import { useEffect, useSyncExternalStore, type ReactNode } from 'react'
import { usePreferences } from '@/context/preferences-context'
import { getLanguage, setLanguage, subscribeLanguage } from './index'
import { applyDocumentLanguage, chooseLanguage, directionOf } from './document-language'

/**
 * Keeps the active language on the one the preferences, brand and browser choose, live as the
 * preference changes. Mount inside `PreferencesProvider`: signed out it reads this device's copy,
 * signed in the person's own document.
 */
export function LanguageRoot({ children }: { children: ReactNode }) {
  const { preferences } = usePreferences()
  const wanted = chooseLanguage(preferences)
  // The page's direction follows the language actually showing, not the one still loading, so text
  // and layout flip together.
  const active = useSyncExternalStore(subscribeLanguage, getLanguage)

  useEffect(() => {
    setLanguage(wanted).catch((err: unknown) => {
      console.error(`Couldn't switch to ${wanted}; staying on ${getLanguage()}`, err)
    })
  }, [wanted])

  useEffect(() => applyDocumentLanguage(active), [active])

  return <DirectionProvider direction={directionOf(active)}>{children}</DirectionProvider>
}
