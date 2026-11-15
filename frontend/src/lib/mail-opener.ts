/**
 * How something outside the mail screen (a new-mail notification) opens a message or a folder.
 * The mail screen registers itself while mounted, so its rules apply first: an open draft is
 * saved before it goes, and another account is switched to the same way the account menu does.
 * With no mail screen mounted (Settings), the caller goes to the message's address instead.
 */

export interface MailTarget {
  accountId: string
  folder: string
  /** With `uidValidity`: that message in `folder`; without: the folder itself. */
  uid?: number
  uidValidity?: number
}

export type MailOpener = (target: MailTarget) => void

let opener: MailOpener | null = null

/** Registers the mail screen's opener; returns the function that removes it. */
export function registerMailOpener(next: MailOpener): () => void {
  opener = next
  return () => {
    if (opener === next) opener = null
  }
}

export function currentMailOpener(): MailOpener | null {
  return opener
}
