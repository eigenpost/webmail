/** An activity entry's action in words, as the Activity page and the Overview show it. */
import type { ActivityEntry } from '@imapio/api/types'
import type { Translate, TranslationKey } from '@/i18n'

const ACTIONS: Record<string, TranslationKey> = {
  'domain.add': 'admin.activity.domain.add',
  'domain.remove': 'admin.activity.domain.remove',
  'domain.disable': 'admin.activity.domain.disable',
  'domain.enable': 'admin.activity.domain.enable',
  'domain.catch_all': 'admin.activity.domain.catchAll',
  'mailbox.add': 'admin.activity.mailbox.add',
  'mailbox.invite': 'admin.activity.mailbox.invite',
  'mailbox.password': 'admin.activity.mailbox.password',
  'mailbox.disable': 'admin.activity.mailbox.disable',
  'mailbox.enable': 'admin.activity.mailbox.enable',
  'mailbox.remove': 'admin.activity.mailbox.remove',
  'mailbox.limits': 'admin.activity.mailbox.limits',
  'address.add': 'admin.activity.address.add',
  'address.remove': 'admin.activity.address.remove',
  'alias.add': 'admin.activity.alias.add',
  'alias.update': 'admin.activity.alias.update',
  'alias.remove': 'admin.activity.alias.remove',
  'brand.set': 'admin.activity.brand.set',
  'brand.remove': 'admin.activity.brand.remove',
  'provider.set': 'admin.activity.provider.set',
  'provider.remove': 'admin.activity.provider.remove',
  'queue.retry': 'admin.activity.queue.retry',
  'queue.hold': 'admin.activity.queue.hold',
  'queue.release': 'admin.activity.queue.release',
  'queue.remove': 'admin.activity.queue.remove',
  'user.grant_admin': 'admin.activity.user.grantAdmin',
  'user.revoke_admin': 'admin.activity.user.revokeAdmin',
  'user.disable_2fa': 'admin.activity.user.disable2fa',
  'user.sign_out': 'admin.activity.user.signOut',
  'invitation.add': 'admin.activity.invitation.add',
  'invitation.resend': 'admin.activity.invitation.resend',
  'invitation.remove': 'admin.activity.invitation.remove',
  'import.start': 'admin.activity.import.start',
  'import.stop': 'admin.activity.import.stop',
}

/** An entry's action in words; one this app doesn't know shows as sent. */
export function activityText(entry: ActivityEntry, t: Translate): string {
  const key = ACTIONS[entry.action]
  return key === undefined ? entry.action : t(key)
}
