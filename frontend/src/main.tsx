import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import './index.css'
import App from './App.tsx'
import { TooltipProvider } from '@/components/ui/tooltip'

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
