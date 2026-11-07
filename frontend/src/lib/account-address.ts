import type { AccountListItem } from '@/lib/api-types'

/**
 * The address an account is shown and sends as: the backend's `address` when it knows
 * one (specs/018 contracts/reply-forward.md), else the IMAP login, which may be a bare
 * local part on a `username: localpart` server.
 */
export function accountAddress(account: Pick<AccountListItem, 'address' | 'imapUsername'>): string {
  return account.address ?? account.imapUsername
}
