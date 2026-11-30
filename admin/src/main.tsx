import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import './index.css'
import { setLanguage } from '@/i18n'
import { chooseLanguage } from '@imapio/i18n/document-language'
import { App } from './App.tsx'

function render() {
  createRoot(document.getElementById('root')!).render(
    <StrictMode>
      <App />
    </StrictMode>,
  )
}

// The language before the first render, so the screen doesn't show English and then switch: the
// address's brand language, else the browser's. If it can't load, the app starts in English.
const initial = chooseLanguage(null)
setLanguage(initial).then(render, (err: unknown) => {
  console.error(`Couldn't load ${initial}; starting in English`, err)
  render()
})
