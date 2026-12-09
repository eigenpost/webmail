/** The sender card's form values: sign-in as chosen, and the invitation sender as typed and as sent. */
import type { InvitationMailSetting, InvitationMailUpdate } from '@eigenpost/api/types'

export type SignInMode = 'password' | 'none'

/** Without a user name the server is sent to without signing in, whatever password may still be stored. */
export function signInModeOf(username: string | undefined): SignInMode {
  return (username ?? '') === '' ? 'none' : 'password'
}

/** The invitation sender as typed: an empty From is off. */
export interface InvitationsDraft {
  from: string
  mode: SignInMode
  username: string
  password: string
  replacing: boolean
}

export const NO_INVITATION_SENDER: InvitationMailSetting = { address: '', username: '', passwordSet: false }

export function invitationsDraft(stored: InvitationMailSetting): InvitationsDraft {
  return {
    from: stored.address,
    mode: signInModeOf(stored.username),
    username: stored.username,
    password: '',
    replacing: !stored.passwordSet,
  }
}

/** The draft as `PUT` and the test take it. Off, or no sign-in, sends no user name and drops any password. */
export function invitationsUpdate(draft: InvitationsDraft): InvitationMailUpdate {
  const address = draft.from.trim()
  if (address === '' || draft.mode === 'none') return { address, username: '', password: '' }
  return {
    address,
    username: draft.username.trim(),
    ...(draft.replacing && draft.password !== '' ? { password: draft.password } : {}),
  }
}

export function invitationsDirty(draft: InvitationsDraft, stored: InvitationMailSetting): boolean {
  const address = draft.from.trim()
  if (address !== stored.address) return true
  // Off, the rest of the group isn't sent as typed.
  if (address === '') return false
  if (draft.mode !== signInModeOf(stored.username)) return true
  return draft.mode === 'password' && (draft.username.trim() !== stored.username || draft.password !== '')
}
