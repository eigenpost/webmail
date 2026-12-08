/**
 * `HumanCheck` renders Cloudflare's Turnstile widget for a form the operator protects. Cloudflare's
 * script loads on first use, once per page, and never when the check is off. The widget stays
 * invisible unless Cloudflare wants a click; its token goes to the form through `onToken`, and
 * `null` whenever there is no usable token (expired, reset). A token is good for one request, so
 * the form calls `reset()` after every answer from the server.
 */
import { useEffect, useEffectEvent, useImperativeHandle, useRef, useSyncExternalStore, type Ref } from 'react'
import { getLanguage, subscribeLanguage, useT } from '@eigenpost/i18n'
import { Notice } from '@eigenpost/ui/components/notice'
import type { HumanCheckState } from './use-human-check'

const SCRIPT_URL = 'https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit'

/** The routes the server binds a token to; Cloudflare reports it back and the server compares. */
export type HumanCheckAction = 'sign-in' | 'forgot-password'

interface TurnstileRenderOptions {
  sitekey: string
  action: HumanCheckAction
  appearance: 'always' | 'execute' | 'interaction-only'
  theme: 'auto' | 'light' | 'dark'
  language: string
  callback: (token: string) => void
  'error-callback': (code: string) => boolean
  'expired-callback': () => void
}

/** The part of Cloudflare's `window.turnstile` this page uses. */
interface Turnstile {
  render: (container: HTMLElement, options: TurnstileRenderOptions) => string | null | undefined
  reset: (widgetId: string) => void
  remove: (widgetId: string) => void
}

declare global {
  interface Window {
    turnstile?: Turnstile
  }
}

let loading: Promise<Turnstile> | null = null

function loadTurnstile(): Promise<Turnstile> {
  if (window.turnstile) return Promise.resolve(window.turnstile)
  if (loading) return loading
  loading = new Promise<Turnstile>((resolve, reject) => {
    const script = document.createElement('script')
    script.src = SCRIPT_URL
    script.async = true
    script.onload = () => {
      if (window.turnstile) resolve(window.turnstile)
      else reject(new Error('Turnstile script loaded without window.turnstile'))
    }
    script.onerror = () => {
      // A later form may try again (after the network comes back) rather than reuse the failure.
      loading = null
      script.remove()
      reject(new Error('Turnstile script failed to load'))
    }
    document.head.appendChild(script)
  })
  return loading
}

/** Turnstile's name for the UI language: it knows Chinese by region, not by script. */
function turnstileLanguage(code: string): string {
  const lower = code.toLowerCase()
  return lower === 'zh-hans' ? 'zh-cn' : lower
}

export interface HumanCheckHandle {
  /** Drops the used token and asks Cloudflare for a fresh one. */
  reset: () => void
}

export interface HumanCheckProps {
  siteKey: string
  action: HumanCheckAction
  /** The token to send, or null when there is none. */
  onToken: (token: string | null) => void
  /** The script or the widget failed; the form can't be sent until the page is reloaded. */
  onLoadFailed: () => void
  ref?: Ref<HumanCheckHandle>
}

export function HumanCheck({ siteKey, action, onToken, onLoadFailed, ref }: HumanCheckProps) {
  const container = useRef<HTMLDivElement>(null)
  const widget = useRef<{ turnstile: Turnstile; id: string } | null>(null)
  const language = turnstileLanguage(useSyncExternalStore(subscribeLanguage, getLanguage))
  const tokenChanged = useEffectEvent((token: string | null) => onToken(token))
  const loadFailed = useEffectEvent(() => onLoadFailed())

  useImperativeHandle(
    ref,
    () => ({
      reset: () => {
        onToken(null)
        if (widget.current) widget.current.turnstile.reset(widget.current.id)
      },
    }),
    [onToken],
  )

  useEffect(() => {
    let active = true
    tokenChanged(null)
    loadTurnstile()
      .then((turnstile) => {
        const element = container.current
        if (!active || element === null) return
        const id = turnstile.render(element, {
          sitekey: siteKey,
          action,
          appearance: 'interaction-only',
          theme: 'auto',
          language,
          callback: (token) => {
            if (active) tokenChanged(token)
          },
          'error-callback': (code) => {
            console.warn('Turnstile failed', code)
            if (active) {
              tokenChanged(null)
              loadFailed()
            }
            // Handled here; Cloudflare needn't log it again.
            return true
          },
          'expired-callback': () => {
            if (active) tokenChanged(null)
          },
        })
        if (typeof id === 'string') widget.current = { turnstile, id }
        else loadFailed()
      })
      .catch((err: unknown) => {
        console.warn('Could not load the human check', err)
        if (active) loadFailed()
      })
    return () => {
      active = false
      if (widget.current) {
        widget.current.turnstile.remove(widget.current.id)
        widget.current = null
      }
    }
  }, [siteKey, action, language])

  return <div ref={container} className="flex justify-center empty:hidden" />
}

/** The line under a form's submit button while its human check holds it: why, or that it failed. */
export function HumanCheckStatus({ id, state }: { id: string; state: HumanCheckState }) {
  const t = useT()
  if (state.failed) {
    return (
      <Notice id={id} tone="danger">
        {t('auth.humanCheck.loadFailed')}
      </Notice>
    )
  }
  if (!state.waiting) return null
  return (
    <p id={id} role="status" className="text-center text-sm text-muted-foreground">
      {t('auth.humanCheck.checking')}
    </p>
  )
}
