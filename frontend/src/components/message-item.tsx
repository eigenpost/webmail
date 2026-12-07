/**
 * One open message as the reading pane shows it, alone or in a conversation: its header, then
 * its body and attachments (`message-content.tsx`). A message read alone and every open message
 * of a conversation are this one component, so they look the same. Alone, a hairline parts the
 * header from the body; in a conversation the line parts messages, and space parts the two.
 */
import { useId, type ReactNode } from 'react'
import { ActionMenu, type MenuAction } from '@/components/action-menu'
import { MessageBody } from '@/components/message-content'
import { MessageHeader, type HeaderAddress } from '@/components/message-header'
import type { MessageContent } from '@/hooks/use-message-content'
import { cn } from '@eigenpost/ui/lib/utils'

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
  /** The header folds the message back to its one line. */
  onCollapse?: () => void
  /** A bar between the header and the body (a scheduled message's). */
  notice?: ReactNode
  /** The calendar invitation the message carries, between the header and the body. */
  invitation?: ReactNode
  /** A hairline under the header (a message read alone). */
  divided?: boolean
  /** What R, A and F answer, among several open messages: marked at the header's edge as the list
   * marks the row in use. */
  target?: boolean
  /** The trailing quote repeats another message of the conversation: it hides behind `•••`. */
  foldQuote?: boolean
  /** Who and when ("Bob, Yesterday 12:12"): the message's hidden heading and its toggle's name. */
  label: string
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
  invitation,
  divided = true,
  target = false,
  foldQuote = false,
  label,
}: MessageItemProps) {
  const headingId = useId()
  return (
    <article aria-labelledby={headingId} className="flex flex-col">
      {/* Screen readers move from message to message by heading. */}
      <h2 id={headingId} className="sr-only">
        {label}
      </h2>
      <ActionMenu groups={menu}>
        <div
          className={cn(
            'relative px-3',
            compact ? 'pt-2' : 'pt-3',
            divided ? cn('border-b', compact ? 'pb-3' : 'pb-4') : compact ? 'pb-1' : 'pb-2',
            target && 'before:absolute before:inset-y-2 before:start-0 before:w-0.5 before:rounded-full before:bg-(--selection-bar)',
          )}
        >
          {/* The whole header folds the message, as its folded line opens it; the name, the
              recipients, the date and the buttons on it keep their own clicks. */}
          {onCollapse && (
            <button
              type="button"
              aria-expanded={true}
              aria-label={label}
              data-message-toggle=""
              onClick={onCollapse}
              className="absolute inset-0 cursor-pointer outline-none transition-colors hover:bg-muted/50 focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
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
      {invitation}
      <MessageBody content={content} foldQuote={foldQuote} />
    </article>
  )
}
