/**
 * An action the account or its server lacks stays where people look for it, disabled,
 * with the reason (DESIGN.md "Actions and menus"). An action that means nothing where it is
 * (Mark as unread in Sent) is left out instead.
 */

/** A menu item that can't run here: muted at full opacity, so its reason stays readable. */
export const UNAVAILABLE_ITEM = 'text-muted-foreground data-disabled:opacity-100'

/** A toolbar button that can't run here: dimmed by the button's own `aria-disabled` style,
 * but it keeps the pointer, so hovering shows the reason and a click or tap tells it. */
export const UNAVAILABLE_BUTTON = 'aria-disabled:pointer-events-auto hover:bg-transparent'

/** A move's notice when the server didn't say where the message went, so there is
 * nothing to move back. */
export function cantUndo(text: string): string {
  return `${text}. Can't undo on this server`
}

/** The reasons, one wording per cause. */
export const NO_ARCHIVE_FOLDER = 'No Archive folder'
export const NO_TRASH_FOLDER = 'No Trash folder'
export const NO_SPAM_FOLDER = 'No Spam folder'
