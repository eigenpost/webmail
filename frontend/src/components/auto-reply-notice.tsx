/**
 * The mail screen's "Auto-reply on" line: shown at the top
 * of the list pane while the open account's auto-reply is on and not ended, with a way to its
 * settings. It is a setting the person chose, not a connection condition, so it never goes in the top
 * banner.
 */
import { useState } from 'react'
import { useNavigate } from 'react-router'
import { Button } from '@eigenpost/ui/components/button'
import { useAutoReply } from '@/hooks/use-auto-reply'
import { accountPath } from '@/lib/settings-index'
import { useT } from '@/i18n'
import { formatCalendarDay } from '@eigenpost/i18n/format-date'

/** Accounts whose line was dismissed. Outside the component so it stays hidden when the mailbox
 * remounts (Settings and back, switching account); a page refresh brings it back. */
const dismissed = new Set<string>()

export interface AutoReplyNoticeProps {
  accountId: string
  /** The line is gone, with the button that had focus: the caller moves focus on. */
  onDismissed: () => void
}

export function AutoReplyNotice({ accountId, onDismissed }: AutoReplyNoticeProps) {
  const { data } = useAutoReply(accountId)
  const navigate = useNavigate()
  const t = useT()
  const [hidden, setHidden] = useState(() => dismissed.has(accountId))

  if (hidden || !data || !data.available || !data.on || data.ended) return null

  return (
    <div className="flex items-center justify-between gap-1 border-b px-3 py-2 text-xs text-muted-foreground pointer-coarse:py-0">
      <span className="min-w-0 flex-1 ps-1 wrap-break-word">
        {data.scheduled && data.start
          ? t('reading.autoReply.from', { date: formatCalendarDay(data.start) })
          : t('reading.autoReply.on')}
      </span>
      <Button
        type="button"
        variant="ghost"
        size="xs"
        aria-label={t('reading.autoReply.settingsLabel')}
        onClick={() => void navigate(accountPath(accountId, 'auto-reply'))}
        className="shrink-0 bg-primary/10 text-brand-text hover:bg-primary/20 hover:text-brand-text dark:hover:bg-primary/20"
      >
        {t('reading.autoReply.settings')}
      </Button>
      <Button
        type="button"
        variant="ghost"
        size="xs"
        aria-label={t('reading.autoReply.dismissLabel')}
        onClick={() => {
          dismissed.add(accountId)
          setHidden(true)
          onDismissed()
        }}
        className="shrink-0 text-muted-foreground hover:text-foreground"
      >
        {t('reading.autoReply.dismiss')}
      </Button>
    </div>
  )
}
