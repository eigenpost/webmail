import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import './index.css'
import App from './App.tsx'
import { TooltipProvider } from '@eigenpost/ui/components/tooltip'
import { setLanguage } from '@/i18n'
import { chooseLanguage } from '@/i18n/document-language'
import { listenForInstallPrompt } from '@/lib/install-prompt'
import { mergedPreferences, readLocalCopy } from '@/lib/preferences'
import { registerServiceWorker } from '@/lib/sw-register'

// The browser offers installing once, early; catch it before anything else can miss it.
listenForInstallPrompt()
registerServiceWorker()

function render() {
  createRoot(document.getElementById('root')!).render(
    <StrictMode>
      {/* No provider was mounted anywhere, so every `<Tooltip>` (sidebar's included)
          fell back to base-ui's own default hover delay instead of this project's
          `delay={0}` default (tooltip.tsx) — this is what made the sidebar's tooltips
          feel slow. */}
      <TooltipProvider>
        <App />
      </TooltipProvider>
    </StrictMode>,
  )
}

// Load the language this device last chose before the first render, so the screen doesn't show
// English and then switch. If it can't load, the app starts in English and says why in the console.
const initial = chooseLanguage(mergedPreferences(readLocalCopy()))
setLanguage(initial).then(render, (err: unknown) => {
  console.error(`Couldn't load ${initial}; starting in English`, err)
  render()
})
