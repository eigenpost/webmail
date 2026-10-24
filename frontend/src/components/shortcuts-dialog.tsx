/**
 * The keyboard shortcuts list (spec 020 R6): every shortcut in groups plus the touch
 * gestures. One dialog for the whole app, owned by `ShortcutsProvider`; Shift + / on the
 * mail screens and "Keyboard shortcuts" in the user menu open it.
 */
import { Fragment, useCallback, useState, type ReactNode } from 'react'
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { ShortcutsContext } from '@/context/shortcuts-context'

/** A key as printed on it, with a spoken name when the legend is a symbol. */
interface Key {
  legend: string
  name?: string
}

interface Shortcut {
  /** Alternatives joined by "or"; each alternative is one key or a gesture. */
  keys: Key[]
  /** Keys shown side by side without "or": pressed separately for related actions
   * ("Home End": first, last) or together ("Shift /"). */
  separate?: boolean
  gesture?: boolean
  action: string
}

const UP: Key = { legend: '↑', name: 'Up arrow' }
const DOWN: Key = { legend: '↓', name: 'Down arrow' }
const HOME: Key = { legend: 'Home' }
const END: Key = { legend: 'End' }

const GROUPS: { title: string; shortcuts: Shortcut[] }[] = [
  {
    title: 'Anywhere',
    shortcuts: [
      { keys: [{ legend: 'C' }], action: 'New message' },
      { keys: [{ legend: 'R' }], action: 'Reply' },
      { keys: [{ legend: 'A' }], action: 'Reply all' },
      { keys: [{ legend: 'F' }], action: 'Forward' },
      { keys: [{ legend: 'J' }, { legend: 'K' }], separate: true, action: 'Next, previous message' },
      { keys: [{ legend: '/' }], action: 'Search' },
      { keys: [{ legend: 'Shift' }, { legend: '/' }], separate: true, action: 'Keyboard shortcuts' },
    ],
  },
  {
    title: 'Message list',
    shortcuts: [
      { keys: [UP, DOWN], separate: true, action: 'Move (opens beside the list)' },
      { keys: [HOME, END], separate: true, action: 'First, last' },
      { keys: [{ legend: 'Shift' }, UP, DOWN], separate: true, action: 'Select a range' },
      { keys: [{ legend: 'X' }], action: 'Select' },
      { keys: [{ legend: 'U' }], action: 'Read or unread' },
      { keys: [{ legend: 'E' }], action: 'Archive' },
      { keys: [{ legend: '#' }, { legend: 'Delete' }], action: 'Delete' },
    ],
  },
  {
    title: 'Compose',
    shortcuts: [
      { keys: [UP, DOWN], separate: true, action: 'Resize' },
      { keys: [HOME, END], separate: true, action: 'Smallest, largest' },
    ],
  },
  {
    title: 'Touch',
    shortcuts: [
      { keys: [{ legend: 'Long press' }], gesture: true, action: 'Select' },
      { keys: [{ legend: 'Tap the avatar' }], gesture: true, action: 'Tick' },
    ],
  },
]

function groupId(title: string): string {
  return `shortcuts-${title.toLowerCase().replace(/\s+/g, '-')}`
}

function Kbd({ legend, name }: Key) {
  return (
    <kbd className="inline-flex h-5 min-w-5 items-center justify-center rounded border bg-muted px-1 font-sans text-xs text-muted-foreground">
      {name ? (
        <>
          <span aria-hidden="true">{legend}</span>
          <span className="sr-only">{name}</span>
        </>
      ) : (
        legend
      )}
    </kbd>
  )
}

function Keys({ shortcut }: { shortcut: Shortcut }): ReactNode {
  if (shortcut.gesture) return shortcut.keys.map((key) => key.legend).join(' or ')
  return shortcut.keys.map((key, i) => (
    <Fragment key={key.legend}>
      {i > 0 && !shortcut.separate && <span className="text-xs text-muted-foreground">or</span>}
      <Kbd {...key} />
    </Fragment>
  ))
}

export function ShortcutsDialog({
  open,
  onOpenChange,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[calc(100dvh-2rem)] grid-rows-[auto_minmax(0,1fr)] sm:max-w-md">
        <DialogHeader>
          <DialogTitle>Keyboard shortcuts</DialogTitle>
        </DialogHeader>
        <div className="-mx-4 -mb-4 flex flex-col gap-5 overflow-y-auto px-4 pb-4">
          {GROUPS.map((group) => (
            <section key={group.title} aria-labelledby={groupId(group.title)} className="flex flex-col gap-2">
              <h3 id={groupId(group.title)} className="text-sm font-medium">
                {group.title}
              </h3>
              <dl className="grid grid-cols-[8rem_1fr] gap-x-4 gap-y-2">
                {group.shortcuts.map((shortcut) => (
                  <Fragment key={shortcut.action + shortcut.keys[0]!.legend}>
                    <dt className="flex flex-wrap items-center gap-1">
                      <Keys shortcut={shortcut} />
                    </dt>
                    <dd className="self-center">{shortcut.action}</dd>
                  </Fragment>
                ))}
              </dl>
            </section>
          ))}
        </div>
      </DialogContent>
    </Dialog>
  )
}

/** Holds the dialog's open state for the whole app and provides the way to open it. */
export function ShortcutsProvider({ children }: { children: ReactNode }) {
  const [open, setOpen] = useState(false)
  const show = useCallback(() => setOpen(true), [])
  return (
    <ShortcutsContext value={show}>
      {children}
      <ShortcutsDialog open={open} onOpenChange={setOpen} />
    </ShortcutsContext>
  )
}
