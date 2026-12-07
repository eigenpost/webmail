/**
 * Dragging inside the mail screen: messages onto a sidebar folder, and the person's own
 * folders into a new order. The browser's own drag and drop, started only from a mouse or
 * pen, so touch keeps long press for selecting. Each drag has a private type, so compose,
 * other drop zones and other apps ignore it.
 */
import type { DragEvent } from 'react'
import { formatMessages } from '@/lib/format-count'

export const MESSAGES_DRAG_TYPE = 'application/x-imapio-messages' // Stored name, kept from before the rename.
export const FOLDER_DRAG_TYPE = 'application/x-imapio-folder' // Stored name, kept from before the rename.

/** Whether a press of this pointer may start a drag. */
export function dragsWith(pointerType: string): boolean {
  return pointerType === 'mouse' || pointerType === 'pen'
}

export function carries(event: DragEvent, type: string): boolean {
  return event.dataTransfer.types.includes(type)
}

/** Starts a drag of `count` messages, its image reading "3 messages". */
export function startMessagesDrag(event: DragEvent, count: number) {
  event.dataTransfer.effectAllowed = 'move'
  event.dataTransfer.setData(MESSAGES_DRAG_TYPE, String(count))
  const image = document.createElement('div')
  image.textContent = formatMessages(count)
  image.className = 'fixed -top-96 start-0 rounded-md bg-primary px-2 py-1 text-xs font-medium text-primary-foreground'
  document.body.append(image)
  event.dataTransfer.setDragImage(image, -12, -12)
  // The browser has taken its picture by the next task.
  window.setTimeout(() => image.remove(), 0)
}
