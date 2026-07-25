/**
 * `MessageList` renders the live message summary list for a folder (via `useMessages`),
 * with "load more" cursor pagination on the `before` `FetchWindow` field
 * (contracts/rest-api.md: `GET .../messages?limit=&before=`). Since `useMessages` only
 * ever reflects the *latest* fetched window/page, this component accumulates pages
 * locally so "load more" appends rather than replaces.
 */
import { useEffect, useRef, useState } from 'react'
import { ApiError } from '@/lib/api'
import { useMessages, type MessageWindow } from '@/hooks/use-messages'
import type { MessageSummary } from '@/lib/api-types'
import { Button } from '@/components/ui/button'
import { cn } from '@/lib/utils'

export interface MessageListProps {
  accountId: string
  folder: string | null
  selectedUid: number | null
  onSelectMessage: (uid: number) => void
}

const PAGE_SIZE = 50

export function MessageList({ accountId, folder, selectedUid, onSelectMessage }: MessageListProps) {
  const [win, setWin] = useState<MessageWindow>({ limit: PAGE_SIZE })
  const [accumulated, setAccumulated] = useState<MessageSummary[]>([])
  const isLoadMoreRef = useRef(false)

  // Reset accumulated pages and the fetch window whenever the folder changes.
  useEffect(() => {
    isLoadMoreRef.current = false
    setWin({ limit: PAGE_SIZE })
    setAccumulated([])
  }, [folder])

  const { data, error, loading } = useMessages(accountId, folder, win)

  useEffect(() => {
    if (data === null) return
    if (isLoadMoreRef.current) {
      setAccumulated((prev) => [...prev, ...data])
    } else {
      setAccumulated(data)
    }
    isLoadMoreRef.current = false
  }, [data])

  if (folder === null) {
    return <div className="p-3 text-sm text-muted-foreground">Select a folder</div>
  }

  if (error) {
    const code = error instanceof ApiError ? error.code : undefined
    let message = 'Something went wrong loading messages.'
    if (code === 'imap_unavailable') {
      message = 'Mail server unreachable. There is a problem connecting to IMAP right now.'
    } else if (code === 'reauth_required') {
      message = 'Please sign in again to view your messages.'
    } else if (code === 'not_found') {
      message = 'Folder not found.'
    }
    return (
      <div className="p-3 text-sm text-destructive" role="alert">
        {message}
      </div>
    )
  }

  if (loading && accumulated.length === 0) {
    return (
      <div className="p-3 text-sm text-muted-foreground" role="status">
        Loading messages…
      </div>
    )
  }

  if (accumulated.length === 0) {
    return <div className="p-3 text-sm text-muted-foreground">No messages in this folder</div>
  }

  function handleLoadMore() {
    if (accumulated.length === 0) return
    const oldestUid = Math.min(...accumulated.map((m) => m.uid))
    isLoadMoreRef.current = true
    setWin({ limit: PAGE_SIZE, before: oldestUid })
  }

  return (
    <div className="flex flex-col">
      <ul className="flex flex-col" aria-label="Messages">
        {accumulated.map((message) => {
          const isSelected = message.uid === selectedUid
          const isUnread = !message.flags.includes('\\Seen')
          const from = message.envelope.from[0] ?? '(unknown sender)'
          let dateLabel = message.envelope.date
          const parsed = new Date(message.envelope.date)
          if (!Number.isNaN(parsed.getTime())) {
            dateLabel = parsed.toLocaleString()
          }
          return (
            <li key={message.uid}>
              <button
                type="button"
                onClick={() => onSelectMessage(message.uid)}
                aria-current={isSelected ? 'true' : undefined}
                className={cn(
                  'flex w-full flex-col items-start gap-0.5 rounded-lg px-2.5 py-1.5 text-left text-sm transition-colors hover:bg-muted',
                  isSelected && 'bg-muted',
                )}
              >
                <span className="flex w-full items-center gap-1.5">
                  {isUnread && (
                    <span
                      aria-label="unread"
                      className="inline-block size-2 shrink-0 rounded-full bg-primary"
                    />
                  )}
                  <span className={cn('truncate', isUnread && 'font-semibold')}>
                    {message.envelope.subject || '(no subject)'}
                  </span>
                </span>
                <span className="truncate text-xs text-muted-foreground">{from}</span>
                <span className="text-xs text-muted-foreground">{dateLabel}</span>
              </button>
            </li>
          )
        })}
      </ul>
      <div className="p-2">
        <Button
          type="button"
          variant="outline"
          size="sm"
          onClick={handleLoadMore}
          disabled={loading}
        >
          {loading ? 'Loading…' : 'Load more'}
        </Button>
      </div>
    </div>
  )
}
