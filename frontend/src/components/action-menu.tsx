/**
 * Right-click menus: an element's own actions where the pointer already is, also opened by
 * a long press on touch and by the context-menu key or Shift+F10. Wrap only the element
 * itself: inside a trigger the browser's own menu never opens, so a text field or the mail's
 * content must stay outside it. The innermost menu wins.
 */
import { Fragment, type ReactElement, type ReactNode } from 'react'
import {
  ContextMenu,
  ContextMenuContent,
  ContextMenuItem,
  ContextMenuSeparator,
  ContextMenuTrigger,
} from '@/components/ui/context-menu'
import { DropdownMenuSub, DropdownMenuSubContent, DropdownMenuSubTrigger } from '@/components/ui/dropdown-menu'

export interface MenuAction {
  id: string
  label: string
  icon?: ReactNode
  run: () => void
  disabled?: boolean
  destructive?: boolean
  /** A list to pick from instead (Move): `run` is unused. */
  submenu?: { id: string; label: string; run: () => void }[]
}

/** Groups split by separators. Fewer than two actions, or none that can run now: no menu,
 * and the browser's opens. */
export function ActionMenu({ groups, children }: { groups: MenuAction[][]; children: ReactElement }) {
  const shown = groups.filter((group) => group.length > 0)
  const all = shown.flat()
  if (all.length < 2 || all.every((action) => action.disabled)) return children
  return (
    <ContextMenu>
      <ContextMenuTrigger render={children} />
      <ContextMenuContent>
        {shown.map((group, index) => (
          <Fragment key={group[0].id}>
            {index > 0 && <ContextMenuSeparator />}
            {group.map((action) =>
              action.submenu ? (
                <DropdownMenuSub key={action.id}>
                  <DropdownMenuSubTrigger disabled={action.disabled}>
                    {action.icon}
                    {action.label}
                  </DropdownMenuSubTrigger>
                  <DropdownMenuSubContent className="max-h-80">
                    {action.submenu.map((entry) => (
                      <ContextMenuItem key={entry.id} onClick={entry.run}>
                        {entry.label}
                      </ContextMenuItem>
                    ))}
                  </DropdownMenuSubContent>
                </DropdownMenuSub>
              ) : (
              <ContextMenuItem
                key={action.id}
                disabled={action.disabled}
                variant={action.destructive ? 'destructive' : 'default'}
                onClick={action.run}
              >
                {action.icon}
                {action.label}
              </ContextMenuItem>
              ),
            )}
          </Fragment>
        ))}
      </ContextMenuContent>
    </ContextMenu>
  )
}
