/** An activity entry's action in words, as the Activity page and the Overview show it. */
import type { ActivityEntry } from '@eigenpost/api/types'
import type { Translate, TranslationKey } from '@/i18n'

const ACTIONS: Record<string, TranslationKey> = {
  'domain.add': 'admin.activity.domain.add',
  'domain.remove': 'admin.activity.domain.remove',
  'domain.disable': 'admin.activity.domain.disable',
  'domain.enable': 'admin.activity.domain.enable',
  'domain.catch_all': 'admin.activity.domain.catchAll',
  'domain.system_address': 'admin.activity.domain.systemAddress',
  'domain.system_addresses': 'admin.activity.domain.systemAddresses',
  'domain.report_addresses': 'admin.activity.domain.reportAddresses',
  'dkim.rotate': 'admin.activity.dkim.rotate',
  'dkim.remove': 'admin.activity.dkim.remove',
  'mailbox.add': 'admin.activity.mailbox.add',
  'mailbox.invite': 'admin.activity.mailbox.invite',
  'mailbox.password': 'admin.activity.mailbox.password',
  'mailbox.disable': 'admin.activity.mailbox.disable',
  'mailbox.enable': 'admin.activity.mailbox.enable',
  'mailbox.remove': 'admin.activity.mailbox.remove',
  'mailbox.limits': 'admin.activity.mailbox.limits',
  'mailbox.setPasswordLink': 'admin.activity.mailbox.setPasswordLink',
  'mailbox.system.on': 'admin.activity.mailbox.systemOn',
  'mailbox.system.off': 'admin.activity.mailbox.systemOff',
  'mailbox.sendKey.add': 'admin.activity.mailbox.sendKeyAdd',
  'mailbox.sendKey.remove': 'admin.activity.mailbox.sendKeyRemove',
  'mailbox.appPassword.remove': 'admin.activity.mailbox.appPasswordRemove',
  'mailbox.factors.reset': 'admin.activity.mailbox.factorsReset',
  'domain.second_factor': 'admin.activity.domain.secondFactor',
  'address.add': 'admin.activity.address.add',
  'address.remove': 'admin.activity.address.remove',
  'alias.add': 'admin.activity.alias.add',
  'alias.update': 'admin.activity.alias.update',
  'alias.remove': 'admin.activity.alias.remove',
  'brand.create': 'admin.activity.brand.create',
  'brand.set': 'admin.activity.brand.set',
  'brand.assign': 'admin.activity.brand.assign',
  'brand.remove': 'admin.activity.brand.remove',
  'provider.set': 'admin.activity.provider.set',
  'provider.remove': 'admin.activity.provider.remove',
  'queue.retry': 'admin.activity.queue.retry',
  'queue.hold': 'admin.activity.queue.hold',
  'queue.release': 'admin.activity.queue.release',
  'queue.remove': 'admin.activity.queue.remove',
  'hold_rule.add': 'admin.activity.holdRule.add',
  'hold_rule.remove': 'admin.activity.holdRule.remove',
  'suppressed.remove': 'admin.activity.suppressed.remove',
  'user.grant_admin': 'admin.activity.user.grantAdmin',
  'user.revoke_admin': 'admin.activity.user.revokeAdmin',
  'user.disable_2fa': 'admin.activity.user.disable2fa',
  'user.sign_out': 'admin.activity.user.signOut',
  'user.end_session': 'admin.activity.user.endSession',
  'invitation.add': 'admin.activity.invitation.add',
  'invitation.resend': 'admin.activity.invitation.resend',
  'invitation.remove': 'admin.activity.invitation.remove',
  'import.start': 'admin.activity.import.start',
  'import.stop': 'admin.activity.import.stop',
  'setup.finish': 'admin.activity.setup.finish',
  'keys.rotate': 'admin.activity.keys.rotate',
  'settings.signIn': 'admin.activity.settings.signIn',
  'settings.addAccount': 'admin.activity.settings.addAccount',
  'settings.assistants': 'admin.activity.settings.assistants',
  'settings.mailServers': 'admin.activity.settings.mailServers',
  'settings.webmail': 'admin.activity.settings.webmail',
  'settings.systemMail': 'admin.activity.settings.systemMail',
  'settings.adminHosts': 'admin.activity.settings.adminHosts',
  'settings.externalAccounts': 'admin.activity.settings.externalAccounts',
  'settings.access': 'admin.activity.settings.access',
}

/**
 * A name this app doesn't know yet, from a newer server, in readable words rather than the dotted name:
 * "settings.fooBar" reads "Settings: foo bar".
 */
function readable(action: string): string {
  const [area = '', ...rest] = action
    .split('.')
    .map((part) =>
      part
        .replace(/([a-z0-9])([A-Z])/g, '$1 $2')
        .replace(/[_-]+/g, ' ')
        .trim()
        .toLowerCase(),
    )
    .filter((part) => part !== '')
  const head = area.charAt(0).toUpperCase() + area.slice(1)
  return rest.length === 0 ? head : `${head}: ${rest.join(' ')}`
}

/** An entry's action in words; one this app doesn't know is spelled out from its name. */
export function activityText(entry: ActivityEntry, t: Translate): string {
  const key = ACTIONS[entry.action]
  if (key !== undefined) return t(key)
  return readable(entry.action) || entry.action
}
