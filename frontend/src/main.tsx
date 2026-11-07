import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import './index.css'
import App from './App.tsx'
import { TooltipProvider } from '@/components/ui/tooltip'
import { brand } from '@/lib/brand'

// A supplied logo replaces Imapio's own tab icon (index.html links /favicon.svg).
if (brand.logoUrl) {
  const icon = document.querySelector<HTMLLinkElement>('link[rel="icon"]')
  if (icon) {
    icon.removeAttribute('type')
    icon.href = brand.logoUrl
  }
}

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
