/**
 * The keyboard shortcuts list: four small groups, keys only. One dialog
 * for the whole app, owned by `ShortcutsProvider`; Shift + / on the mail screens and
 * "Keyboard shortcuts" in the user menu open it.
 */
import { Fragment, useCallback, useState, type ReactNode } from 'react'
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@eigenpost/ui/components/dialog'
import { ShortcutsContext } from '@/context/shortcuts-context'
import { useT, type TranslationKey } from '@/i18n'

/** A key as printed on it, with a spoken name when the legend is a symbol: a key's own name
 * (`name`), or a phrase for several keys (`nameKey`). */
interface Key {
  legend: string
  name?: string
  nameKey?: TranslationKey
}

interface Shortcut {
  /** Alternatives joined by "or". */
  keys: Key[]
  /** Keys shown side by side without "or": pressed separately for related actions
   * ("J K": next, previous) or together ("Shift /"). */
  separate?: boolean
  action: TranslationKey
}

const MOD_KEY = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform) ? '⌘' : 'Ctrl'

// One small set, plus compose's own keys. Arrow keys, Delete and the compose dock's keys work but
// are not listed.
const GROUPS: { id: string; title: TranslationKey; shortcuts: Shortcut[] }[] = [
  {
    id: 'move',
    title: 'shell.shortcuts.move',
    shortcuts: [
      { keys: [{ legend: 'J' }, { legend: 'K' }], separate: true, action: 'shell.shortcuts.nextPrevious' },
      { keys: [{ legend: 'N' }, { legend: 'P' }], separate: true, action: 'shell.shortcuts.nextPreviousInConversation' },
      { keys: [{ legend: 'O' }], action: 'shell.shortcuts.openFold' },
      { keys: [{ legend: 'Esc', name: 'Escape' }], action: 'shell.shortcuts.close' },
    ],
  },
  {
    id: 'write',
    title: 'shell.shortcuts.write',
    shortcuts: [
      { keys: [{ legend: 'C' }], action: 'shell.shortcuts.newMessage' },
      { keys: [{ legend: 'Shift' }, { legend: 'C' }], separate: true, action: 'shell.shortcuts.newMessageInWindow' },
      { keys: [{ legend: 'R' }], action: 'shell.shortcuts.reply' },
      { keys: [{ legend: 'A' }], action: 'shell.shortcuts.replyAll' },
      { keys: [{ legend: 'F' }], action: 'shell.shortcuts.forward' },
    ],
  },
  {
    id: 'compose',
    title: 'shell.shortcuts.compose',
    shortcuts: [
      { keys: [{ legend: MOD_KEY }, { legend: 'Enter' }], separate: true, action: 'shell.shortcuts.send' },
      {
        keys: [{ legend: MOD_KEY }, { legend: 'Shift' }, { legend: 'Enter' }],
        separate: true,
        action: 'shell.shortcuts.sendAndArchive',
      },
      { keys: [{ legend: 'Esc', name: 'Escape' }], action: 'shell.shortcuts.minimise' },
      {
        keys: [{ legend: 'Ctrl' }, { legend: 'Alt' }, { legend: '←↑→↓', nameKey: 'shell.shortcuts.arrowKey' }],
        separate: true,
        action: 'shell.shortcuts.swapTile',
      },
    ],
  },
  {
    id: 'act',
    title: 'shell.shortcuts.act',
    shortcuts: [
      { keys: [{ legend: 'E' }], action: 'shell.shortcuts.archive' },
      { keys: [{ legend: '#' }], action: 'shell.shortcuts.delete' },
      { keys: [{ legend: 'U' }], action: 'shell.shortcuts.readUnread' },
      { keys: [{ legend: 'X' }], action: 'shell.shortcuts.select' },
      { keys: [{ legend: '!' }], action: 'shell.shortcuts.spam' },
      { keys: [{ legend: 'M' }], action: 'shell.shortcuts.mute' },
      { keys: [{ legend: 'Z' }], action: 'shell.shortcuts.undo' },
    ],
  },
  {
    id: 'find',
    title: 'shell.shortcuts.find',
    shortcuts: [
      { keys: [{ legend: '/' }], action: 'shell.shortcuts.search' },
      { keys: [{ legend: 'Shift' }, { legend: 'F' }], separate: true, action: 'shell.shortcuts.filters' },
      { keys: [{ legend: ']' }], action: 'shell.shortcuts.toggleSheet' },
      { keys: [{ legend: MOD_KEY }, { legend: 'K' }], separate: true, action: 'settings.search.label' },
      { keys: [{ legend: 'Shift' }, { legend: '/' }], separate: true, action: 'shell.shortcuts.title' },
    ],
  },
]

function groupId(id: string): string {
  return `shortcuts-${id}`
}

function Kbd({ legend, name, nameKey }: Key) {
  const t = useT()
  const spoken = nameKey ? t(nameKey) : name
  return (
    <kbd className="inline-flex h-5 min-w-5 items-center justify-center rounded border bg-muted px-1 font-sans text-xs text-muted-foreground">
      {spoken ? (
        <>
          <span aria-hidden="true">{legend}</span>
          <span className="sr-only">{spoken}</span>
        </>
      ) : (
        legend
      )}
    </kbd>
  )
}

function Keys({ shortcut }: { shortcut: Shortcut }): ReactNode {
  const t = useT()
  return shortcut.keys.map((key, i) => (
    <Fragment key={key.legend}>
      {i > 0 && !shortcut.separate && <span className="text-xs text-muted-foreground">{t('shell.shortcuts.or')}</span>}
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
  const t = useT()
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[calc(100dvh-2rem)] grid-rows-[auto_minmax(0,1fr)] sm:max-w-md">
        <DialogHeader>
          <DialogTitle>{t('shell.shortcuts.title')}</DialogTitle>
        </DialogHeader>
        <div className="-mx-4 -mb-4 flex flex-col gap-5 overflow-y-auto px-4 pb-4">
          {GROUPS.map((group) => (
            <section key={group.id} aria-labelledby={groupId(group.id)} className="flex flex-col gap-2">
              <h3 id={groupId(group.id)} className="text-sm font-medium">
                {t(group.title)}
              </h3>
              <dl className="grid grid-cols-[8rem_1fr] gap-x-4 gap-y-2">
                {group.shortcuts.map((shortcut) => (
                  <Fragment key={shortcut.action + shortcut.keys[0]!.legend}>
                    <dt className="flex flex-wrap items-center gap-1">
                      <Keys shortcut={shortcut} />
                    </dt>
                    <dd className="self-center">{t(shortcut.action)}</dd>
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
