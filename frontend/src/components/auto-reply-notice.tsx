/**
 * The mail screen's "Auto-reply on" line (specs/023 FR-003, contracts/ui.md): shown at the top
 * of the list pane while the open account's auto-reply is on and not ended, with a way to its
 * settings. It is a setting the person chose, not a 014 condition, so it never goes in the top
 * banner.
 */
import { useState } from 'react'
import { useNavigate } from 'react-router'
import { Button } from '@/components/ui/button'
import { useAutoReply } from '@/hooks/use-auto-reply'
import { formatCalendarDay } from '@/lib/format-date'

/** Accounts whose line was dismissed. Outside the component so it stays hidden when the mailbox
 * remounts (Settings and back, switching account); a page refresh brings it back. */
const dismissed = new Set<string>()

export function AutoReplyNotice({ accountId }: { accountId: string }) {
  const { data } = useAutoReply(accountId)
  const navigate = useNavigate()
  const [hidden, setHidden] = useState(() => dismissed.has(accountId))

  if (hidden || !data || !data.available || !data.on || data.ended) return null

  return (
    <div role="status" className="flex items-center justify-between gap-1 border-b p-2 text-xs text-muted-foreground">
      <span className="min-w-0 flex-1 wrap-break-word">
        {data.scheduled && data.start ? `Auto-reply from ${formatCalendarDay(data.start)}` : 'Auto-reply on'}
      </span>
      <Button
        type="button"
        variant="ghost"
        size="xs"
        onClick={() => void navigate('/settings/auto-reply')}
        className="shrink-0 bg-primary/10 text-primary hover:bg-primary/20 hover:text-primary"
      >
        Settings
      </Button>
      <Button
        type="button"
        variant="ghost"
        size="xs"
        onClick={() => {
          dismissed.add(accountId)
          setHidden(true)
        }}
        className="shrink-0 text-muted-foreground hover:text-foreground"
      >
        Dismiss
      </Button>
    </div>
  )
}
