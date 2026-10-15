/**
 * Opening a message or folder from outside the list (a new-mail notification, spec
 * 014 FR-008). `MailboxView` provides it; both ask "Discard draft?" first when
 * compose has content, like any other navigation.
 */
import { createContext, useContext } from 'react'

export interface OpenMessageApi {
  /** Opens `folder` and the message `uid` in it, if the folder still has `uidValidity`. */
  openMessage: (folder: string, uid: number, uidValidity: number) => void
  openFolder: (folder: string) => void
}

/** Render as the provider: `<OpenMessageContext value={api}>`. */
export const OpenMessageContext = createContext<OpenMessageApi | null>(null)

/** `null` outside a mailbox. */
export function useOpenMessage(): OpenMessageApi | null {
  return useContext(OpenMessageContext)
}
