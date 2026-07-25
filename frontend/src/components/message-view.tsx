/**
 * `MessageView` renders the body of the selected message by streaming it directly from
 * the backend rather than buffering it into a JS string first (Constitution Principle I,
 * applied at the UI layer per plan.md's Frontend Slice amendment).
 *
 * Approach: an `<iframe src={fetchBodyPartUrl(...)} />`. The browser's own network layer
 * streams and progressively renders the response as bytes arrive — no `fetch`/`.text()`
 * buffering happens in our code at all, which is the simplest way to satisfy the
 * no-buffering requirement without hand-rolling a `ReadableStream` reader + incremental
 * DOM update loop. The iframe is sandboxed (`allow-same-origin` only, no `allow-scripts`)
 * since it renders arbitrary/untrusted raw email content.
 *
 * Known limitation: an iframe has no way for the parent page to observe the response
 * status of what it loaded, so a 401/404/502 from this endpoint currently renders as
 * whatever the browser shows for a failed/empty iframe navigation (e.g. a blank frame)
 * rather than one of our distinct ApiError-code messages like FolderList/MessageList do.
 * Building a fully custom streamed-body-with-error-handling renderer would need a
 * ReadableStream reader + incremental text/DOM updates, which is materially more code
 * than this task's scope calls for; documenting the gap here instead.
 */
import { fetchBodyPartUrl } from '@/lib/api'

export interface MessageViewProps {
  accountId: string
  folder: string | null
  uid: number | null
}

export function MessageView({ accountId, folder, uid }: MessageViewProps) {
  if (uid === null || folder === null) {
    return <div className="p-3 text-sm text-muted-foreground">Select a message to view</div>
  }

  const src = fetchBodyPartUrl(accountId, folder, uid, '')

  return (
    <iframe
      title="Message body"
      src={src}
      sandbox="allow-same-origin"
      className="h-full w-full flex-1 border-0"
    />
  )
}
