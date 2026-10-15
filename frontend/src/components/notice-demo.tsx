// T001 demo, removed in T003.
// Open the mailbox with `?notices=demo` to see every tone of the bottom message,
// with and without Undo, and a faked 013 top bar.
import { useEffect, useRef, useState } from 'react'
import { Button } from '@/components/ui/button'
import { useConnection } from '@/context/connection-context'
import { useNotify, type NotifyInput } from '@/context/notify-context'
import { cn } from '@/lib/utils'

const SAMPLES: { label: string; notice: NotifyInput }[] = [
  { label: 'Danger', notice: { tone: 'danger', text: "Couldn't move message" } },
  { label: 'Warning', notice: { tone: 'warning', text: 'Sent, but saving to Sent failed' } },
  { label: 'Success', notice: { tone: 'success', text: 'Sent' } },
  { label: 'Neutral', notice: { tone: 'neutral', text: 'Archived' } },
  {
    label: 'Undo',
    notice: { tone: 'neutral', text: 'Archived', action: { label: 'Undo', onAction: () => {} } },
  },
]

const CYCLE_MS = 3000

/** T001 demo, removed in T003. */
export function NoticeDemo() {
  const [enabled] = useState(() => new URLSearchParams(window.location.search).get('notices') === 'demo')
  if (!enabled) return null
  return <NoticeDemoPanel />
}

/** T001 demo, removed in T003. */
function NoticeDemoPanel() {
  const { imapioDown, setImapioDown } = useConnection()
  const notify = useNotify()
  const [index, setIndex] = useState(0)
  const [cycling, setCycling] = useState(false)
  const [topBar, setTopBar] = useState(false)
  const current = useRef(0)

  // Every pick goes through notify(), so the slot rules apply.
  const pick = (i: number) => {
    current.current = i
    setIndex(i)
    notify(SAMPLES[i].notice)
  }

  useEffect(() => {
    notify(SAMPLES[0].notice)
  }, [notify])

  useEffect(() => {
    if (!cycling) return
    const timer = setInterval(() => {
      current.current = (current.current + 1) % SAMPLES.length
      setIndex(current.current)
      notify(SAMPLES[current.current].notice)
    }, CYCLE_MS)
    return () => clearInterval(timer)
  }, [cycling, notify])

  // Any answered request reports Imapio up again; keep the fake bar showing.
  useEffect(() => {
    if (topBar && !imapioDown) setImapioDown(true)
  }, [topBar, imapioDown, setImapioDown])

  const toggleTopBar = () => {
    if (topBar) setImapioDown(false)
    setTopBar(!topBar)
  }

  return (
    <>
      <div className="absolute top-2 right-2 z-40 flex flex-wrap items-center gap-1 rounded-lg border bg-background p-1 shadow-md">
        {SAMPLES.map((sample, i) => (
          <Button
            key={sample.label}
            type="button"
            variant={index === i ? 'secondary' : 'ghost'}
            size="xs"
            onClick={() => {
              setCycling(false)
              pick(i)
            }}
          >
            {sample.label}
          </Button>
        ))}
        <Button
          type="button"
          variant={cycling ? 'secondary' : 'ghost'}
          size="xs"
          onClick={() => setCycling(!cycling)}
        >
          Cycle
        </Button>
        <Button
          type="button"
          variant={topBar ? 'secondary' : 'ghost'}
          size="xs"
          className={cn(topBar && 'text-destructive')}
          onClick={toggleTopBar}
        >
          Top bar
        </Button>
      </div>
    </>
  )
}
