/**
 * Connection state for the one app-level banner (spec 013 FR-006, research R4,
 * data-model.md "Connection state"). `ConnectionProvider` holds all three inputs:
 *
 * - `offline`: `navigator.onLine` and the window `online`/`offline` events.
 * - `imapioDown`: reported by the api layer and the event stream (`setImapioReporter`).
 * - `mailDown`: belongs to the shown account. Only the account-keyed
 *   `MailConnectionProvider` sets it (`useMailConnection().setMailDown`, T006); it
 *   resets to false when that provider unmounts (account switch, leaving the mailbox),
 *   and a setter from an unmounted mailbox is ignored.
 */
import { createContext, useContext } from 'react'

export type BannerText = "You're offline" | 'Server not responding'

export interface ConnectionInputs {
  offline: boolean
  imapioDown: boolean
  mailDown: boolean
}

/** Offline wins; else either kind of down; else no banner. */
export function bannerText({ offline, imapioDown, mailDown }: ConnectionInputs): BannerText | null {
  if (offline) return "You're offline"
  if (imapioDown || mailDown) return 'Server not responding'
  return null
}

export interface AppConnectionValue extends ConnectionInputs {
  /** Stable across renders. */
  setImapioDown: (down: boolean) => void
  /** Stable across renders. Use `useMailConnection` instead, which scopes it. */
  setMailDown: (down: boolean) => void
}

export interface MailConnectionValue {
  mailDown: boolean
  /** Stable across renders. */
  setMailDown: (down: boolean) => void
}

export const AppConnectionContext = createContext<AppConnectionValue | null>(null)
export const MailConnectionContext = createContext<MailConnectionValue | null>(null)

export interface ConnectionValue extends ConnectionInputs {
  banner: BannerText | null
  setImapioDown: (down: boolean) => void
}

export function useAppConnection(): AppConnectionValue {
  const app = useContext(AppConnectionContext)
  if (app === null) {
    throw new Error('useConnection must be used within a ConnectionProvider')
  }
  return app
}

/** All three inputs and the derived banner. `mailDown` is false with no mailbox mounted. */
export function useConnection(): ConnectionValue {
  const { offline, imapioDown, mailDown, setImapioDown } = useAppConnection()
  return { offline, imapioDown, mailDown, banner: bannerText({ offline, imapioDown, mailDown }), setImapioDown }
}

/** The shown account's mail-server state. Only inside `MailConnectionProvider`. */
export function useMailConnection(): MailConnectionValue {
  const mail = useContext(MailConnectionContext)
  if (mail === null) {
    throw new Error('useMailConnection must be used within a MailConnectionProvider')
  }
  return mail
}
