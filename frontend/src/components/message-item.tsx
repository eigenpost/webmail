/**
 * One open message as the reading pane shows it, alone or in a conversation: its header, the
 * hairline under it, then its body and attachments (`message-content.tsx`). A single message and
 * every open message of a conversation are this one component, so they look the same.
 */
import type { ReactNode } from 'react'
import { ActionMenu, type MenuAction } from '@/components/action-menu'
import { MessageBody } from '@/components/message-content'
import { MessageHeader, type HeaderAddress } from '@/components/message-header'
import type { MessageContent } from '@/hooks/use-message-content'
import { useT } from '@/i18n'
import { cn } from '@imapio/ui/lib/utils'

export interface MessageItemProps {
  content: MessageContent
  ownAddresses: string[]
  compact: boolean
  /** In a conversation: the person's own messages are from `me`. */
  ownAsMe?: boolean
  onWrite?: (person: HeaderAddress) => void
  /** Buttons at the end of the sender's line. */
  actions?: ReactNode
  /** The header's right-click menu. */
  menu: MenuAction[][]
  /** In a conversation of several: the header folds the message back to its one line. */
  onCollapse?: () => void
  /** A bar between the header and the body (a scheduled message's). */
  notice?: ReactNode
  /** `fill`: the mail's frame fills the pane and scrolls inside; `fit`: as tall as its mail. */
  frame: 'fill' | 'fit'
  /** The trailing quote repeats another message of the conversation: it hides behind `•••`. */
  foldQuote?: boolean
  label?: string
}

export function MessageItem({
  content,
  ownAddresses,
  compact,
  ownAsMe = false,
  onWrite,
  actions,
  menu,
  onCollapse,
  notice,
  frame,
  foldQuote = false,
  label,
}: MessageItemProps) {
  const t = useT()
  return (
    <article aria-label={label} className={cn('flex flex-col', frame === 'fill' && 'min-h-0 flex-1')}>
      <ActionMenu groups={menu}>
        <div className={cn('relative border-b px-3', compact ? 'pt-2 pb-3' : 'pt-3 pb-4')}>
          {/* The whole header folds the message, as its folded line opens it; the name, the
              recipients, the date and the buttons on it keep their own clicks. */}
          {onCollapse && (
            <button
              type="button"
              aria-expanded={true}
              aria-label={t('reading.header.collapse')}
              data-message-toggle=""
              onClick={onCollapse}
              className="absolute inset-0 cursor-pointer outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
            />
          )}
          <div
            className={cn(
              'relative flex',
              onCollapse && 'pointer-events-none [&_button]:pointer-events-auto [&_dl]:pointer-events-auto [&_time]:pointer-events-auto',
            )}
          >
            <MessageHeader
              personMenu
              onWrite={onWrite}
              from={content.headerFrom}
              to={content.headerTo}
              cc={content.headerCc}
              date={content.rawDate}
              ownAddresses={ownAddresses}
              compact={compact}
              ownAsMe={ownAsMe}
              actions={actions}
            />
          </div>
        </div>
      </ActionMenu>
      {notice}
      <MessageBody content={content} frame={frame} foldQuote={foldQuote} />
    </article>
  )
}
