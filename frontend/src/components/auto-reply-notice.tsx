/**
 * The mail screen's "Auto-reply on" line (specs/023 FR-003, contracts/ui.md): shown at the top
 * of the list pane while the open account's auto-reply is on and not ended, with Turn off.
 * It is a setting the person chose, not a 014 condition, so it never goes in the top banner.
 */
import { useState } from 'react'
import { Button } from '@/components/ui/button'
import { useNotify } from '@/context/notify-context'
import { useAutoReply } from '@/hooks/use-auto-reply'
import { saveAutoReply } from '@/lib/api'
import type { AutoReply, AutoReplyInput } from '@/lib/api-types'
import { formatCalendarDay } from '@/lib/format-date'

function inputOf(reply: Extract<AutoReply, { available: true }>, on: boolean): AutoReplyInput {
  const input: AutoReplyInput = { on, subject: reply.subject, body: reply.body, days: reply.days }
  if (reply.start) input.start = reply.start
  if (reply.end) input.end = reply.end
  return input
}

export function AutoReplyNotice({ accountId }: { accountId: string }) {
  const { data, setData } = useAutoReply(accountId)
  const notify = useNotify()
  const [pending, setPending] = useState(false)

  if (!data || !data.available || !data.on || data.ended) return null
  const reply = data

  async function turnOff() {
    setPending(true)
    try {
      setData(await saveAutoReply(accountId, inputOf(reply, false)))
      notify({
        tone: 'neutral',
        text: 'Auto-reply off',
        action: {
          label: 'Undo',
          onAction: () => {
            saveAutoReply(accountId, inputOf(reply, true))
              .then(setData)
              .catch((err: unknown) => {
                console.warn('auto-reply not turned back on', err)
                notify({ tone: 'danger', text: 'Auto-reply not turned back on' })
              })
          },
        },
      })
    } catch (err) {
      console.warn('auto-reply not turned off', err)
      notify({ tone: 'danger', text: 'Auto-reply not turned off' })
    } finally {
      setPending(false)
    }
  }

  return (
    <div role="status" className="flex items-center justify-between gap-2 border-b p-2 text-xs text-muted-foreground">
      <span className="min-w-0 wrap-break-word">
        {reply.scheduled && reply.start ? `Auto-reply from ${formatCalendarDay(reply.start)}` : 'Auto-reply on'}
      </span>
      <Button
        type="button"
        variant="ghost"
        size="xs"
        disabled={pending}
        onClick={() => void turnOff()}
        className="shrink-0 text-muted-foreground hover:text-foreground"
      >
        Turn off
      </Button>
    </div>
  )
}
