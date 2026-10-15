// T001 demo, removed in T003.
// Open the mailbox with `?notices=demo` to see every tone of the bottom message,
// with and without Undo, and a faked 013 top bar.
import { useEffect, useState } from 'react'
import { NoticeHost, type NoticeMessage } from '@/components/notice-host'
import { Button } from '@/components/ui/button'
import { useConnection } from '@/context/connection-context'
import { cn } from '@/lib/utils'

const SAMPLES: { label: string; notice: NoticeMessage }[] = [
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
  const [index, setIndex] = useState<number | null>(0)
  const [cycling, setCycling] = useState(false)
  const [topBar, setTopBar] = useState(false)

  useEffect(() => {
    if (!cycling) return
    const timer = setInterval(() => setIndex((i) => ((i ?? -1) + 1) % SAMPLES.length), CYCLE_MS)
    return () => clearInterval(timer)
  }, [cycling])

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
              setIndex(i)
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
      <NoticeHost
        notice={index === null ? null : SAMPLES[index].notice}
        onClose={() => {
          setCycling(false)
          setIndex(null)
        }}
      />
    </>
  )
}
