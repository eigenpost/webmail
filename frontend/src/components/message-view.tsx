/**
 * `MessageView` renders the body of the selected message by streaming it directly from
 * the backend rather than buffering it into a JS string first (Constitution Principle I,
 * applied at the UI layer per plan.md's Frontend Slice amendment).
 *
 * Approach: `fetch` + a `ReadableStream` reader, decoding and appending chunks to a
 * growing text state as they arrive, rendered in a `<pre>`. An `<iframe src=...>` was
 * tried first (simpler, zero JS buffering) but does not actually work for this
 * endpoint: the backend serves `Content-Type: message/rfc822` (confirmed against a live
 * backend/Greenmail instance), which browsers do not render inline in a frame — the pane
 * stayed blank despite a successful 200 response. Streaming via `fetch` sidesteps that
 * (any content-type can be decoded as text) and, as a side benefit, restores the same
 * distinct-per-ApiError-code error states that FolderList/MessageList have, which the
 * iframe approach could not observe at all.
 */
import { useEffect, useRef, useState } from 'react'
import { authorizedFetch, fetchBodyPartUrl } from '@/lib/api'
import type { ApiErrorBody, ApiErrorCode } from '@/lib/api-types'

export interface MessageViewProps {
  accountId: string
  folder: string | null
  uid: number | null
}

type ViewState =
  | { status: 'loading'; text: string }
  | { status: 'done'; text: string }
  | { status: 'error'; code: ApiErrorCode | undefined; message: string }

export function MessageView({ accountId, folder, uid }: MessageViewProps) {
  const [state, setState] = useState<ViewState>({ status: 'loading', text: '' })
  const abortRef = useRef<AbortController | null>(null)

  useEffect(() => {
    abortRef.current?.abort()

    if (uid === null || folder === null) {
      setState({ status: 'loading', text: '' })
      return
    }

    const controller = new AbortController()
    abortRef.current = controller
    setState({ status: 'loading', text: '' })

    async function run() {
      try {
        const url = fetchBodyPartUrl(accountId, folder as string, uid as number, '')
        const response = await authorizedFetch(url, { signal: controller.signal })

        if (!response.ok) {
          let body: Partial<ApiErrorBody> = {}
          try {
            body = (await response.json()) as ApiErrorBody
          } catch {
            // non-JSON error body; fall through with an undefined code
          }
          setState({
            status: 'error',
            code: body.error,
            message: body.message ?? `Request failed with status ${response.status}`,
          })
          return
        }

        if (!response.body) {
          const text = await response.text()
          setState({ status: 'done', text })
          return
        }

        const reader = response.body.getReader()
        const decoder = new TextDecoder()
        let text = ''
        for (;;) {
          const { done, value } = await reader.read()
          if (done) break
          text += decoder.decode(value, { stream: true })
          setState({ status: 'loading', text })
        }
        text += decoder.decode()
        setState({ status: 'done', text })
      } catch (err) {
        if (controller.signal.aborted) return
        setState({
          status: 'error',
          code: undefined,
          message: err instanceof Error ? err.message : 'Failed to load message body.',
        })
      }
    }

    void run()

    return () => {
      controller.abort()
    }
  }, [accountId, folder, uid])

  if (uid === null || folder === null) {
    return <div className="p-3 text-sm text-muted-foreground">Select a message to view</div>
  }

  if (state.status === 'error') {
    let message = 'Something went wrong loading this message.'
    if (state.code === 'imap_unavailable') {
      message = 'Mail server unreachable. There is a problem connecting to IMAP right now.'
    } else if (state.code === 'reauth_required') {
      message = 'Please sign in again to view this message.'
    } else if (state.code === 'not_found') {
      message = 'Message not found.'
    }
    return (
      <div className="p-3 text-sm text-destructive" role="alert">
        {message}
      </div>
    )
  }

  if (state.status === 'loading' && state.text === '') {
    return (
      <div className="p-3 text-sm text-muted-foreground" role="status">
        Loading message…
      </div>
    )
  }

  return (
    <pre className="h-full flex-1 overflow-auto whitespace-pre-wrap wrap-break-word p-3 text-sm">
      {state.text}
    </pre>
  )
}
