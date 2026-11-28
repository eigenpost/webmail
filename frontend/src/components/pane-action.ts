/** The reading pane's toolbar actions (`pane-toolbar.tsx`): each defined once, rendered as a
 * button or a More item, folding into More as the pane narrows. */
import type { ReactNode } from 'react'
import type { MenuAction } from '@/components/action-menu'

/** Which labels a toolbar button shows when the header has room: Reply's first, once
 * every toolbar action shows, plus the label's own room; then Archive's and Delete's,
 * so as the header narrows they go before Reply's. Coarse pointers' 44px
 * buttons need more room. */
export type LabelRoom = 'reply' | 'actions'

/** Where a toolbar action folds into More as the header narrows. */
export type FoldSlot = 'replyAll' | 'forward' | 'archive' | 'delete' | 'unread' | 'flag' | 'spam'

/** A header action, defined once and rendered as a toolbar button or a More item: a
 * command, or a folder menu (Move). */
export type PaneAction = {
  id: string
  label: string
  icon?: ReactNode
  disabled?: boolean
  /** Shown disabled with this reason, for an action the account can't do here. */
  unavailableReason?: string
  destructive?: boolean
  /** A toolbar action that folds into More below its width; absent on Reply (never
   * folds) and on actions that live in More. */
  fold?: FoldSlot
  /** The text under the icon in a phone's bottom bar, where the label would be cut off. */
  short?: string
  /** Shows the label beside the icon when the header has room (Reply, Archive, Delete). */
  labelled?: LabelRoom
} & (
  | { kind: 'command'; onSelect: () => void }
  | { kind: 'folders'; destinations: { value: string; label: string }[]; onPick: (value: string) => void }
)

/** A command action. */
export function paneCommand(
  id: string,
  label: string,
  icon: ReactNode,
  onSelect: () => void,
  options: { disabled?: boolean; unavailableReason?: string; fold?: FoldSlot; destructive?: boolean; labelled?: LabelRoom } = {},
): PaneAction {
  return { kind: 'command', id, label, icon, onSelect, ...options }
}

/** The pane width each folding action needs (the header's own width, not the
 * viewport's), so actions fold from the right end: Spam first, then Flag, Unread, Reply all last; Reply
 * never folds. Fine pointers use 28px buttons; coarse ones 44px, which need more room. */
export const FOLDS: Record<FoldSlot, string> = {
  replyAll: 'hidden not-pointer-coarse:@min-[18rem]:inline-flex pointer-coarse:@min-[16rem]:inline-flex',
  forward: 'hidden not-pointer-coarse:@min-[21rem]:inline-flex pointer-coarse:@min-[19rem]:inline-flex',
  archive: 'hidden not-pointer-coarse:@min-[33rem]:inline-flex pointer-coarse:@min-[33rem]:inline-flex',
  delete: 'hidden not-pointer-coarse:@min-[37rem]:inline-flex pointer-coarse:@min-[48rem]:inline-flex',
  // Read / Unread: beside Delete, so "deal with it later" stays a click away as long as it can.
  unread: 'hidden not-pointer-coarse:@min-[41rem]:inline-flex pointer-coarse:@min-[53rem]:inline-flex',
  flag: 'hidden not-pointer-coarse:@min-[45rem]:inline-flex pointer-coarse:@min-[58rem]:inline-flex',
  // Spam / Not spam: after Flag, so it folds first and the others keep their
  // widths on accounts without a Spam folder.
  spam: 'hidden not-pointer-coarse:@min-[49rem]:inline-flex pointer-coarse:@min-[63rem]:inline-flex',
}


/** `actions` regrouped by id for a right-click menu: answer, mark, file, remove, keep.
 * Ids not present are skipped, so one grouping fits every folder. */
export function regroup(actions: PaneAction[], groups: string[][]): PaneAction[][] {
  return groups.map((ids) => ids.flatMap((id) => actions.filter((action) => action.id === id)))
}

/** Message actions that need no server: another window reads the kept copy, printing
 * prints what is shown, and Select only ticks the row. */
export const LOCAL_MESSAGE_ACTIONS = ['openWindow', 'print', 'select']

/** The message grouping used by every message's right-click menu. */
export const MESSAGE_MENU_GROUPS = [
  ['reply', 'replyAll', 'forward', 'forwardAttachment'],
  ['markRead', 'markUnread', 'flag'],
  ['move', 'copy', 'archive', 'restore', 'spam', 'filterLike'],
  ['delete'],
  ['openWindow', 'download', 'print', 'raw'],
]

/** The same actions as right-click menu items, in their groups; Move becomes a submenu. */
export function paneMenuGroups(groups: PaneAction[][]): MenuAction[][] {
  return groups.map((group) =>
    group.map((action): MenuAction => {
      const base = {
        id: action.id,
        label: action.label,
        icon: action.icon,
        disabled: action.disabled,
        unavailableReason: action.unavailableReason,
        destructive: action.destructive,
      }
      if (action.kind === 'command') return { ...base, run: action.onSelect }
      return {
        ...base,
        run: () => undefined,
        submenu: action.destinations.map((destination) => ({
          id: destination.value,
          label: destination.label,
          run: () => action.onPick(destination.value),
        })),
      }
    }),
  )
}
