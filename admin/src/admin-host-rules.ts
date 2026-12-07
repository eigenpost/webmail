/**
 * What decides the admin app's addresses: which hosts can be one here, which to start setup with, the
 * host in use that a list leaves out, whether a host already reaches this server, asked of the host
 * itself, what each name points at in public DNS, asked of the server, and a refused save in words
 * that name the address it was about.
 */
import { useEffect, useState } from 'react'
import { ApiError, checkAdminHosts } from '@eigenpost/api'
import type { AdminHostCheck } from '@eigenpost/api/types'
import { currentHost, isAdminHost, isHostName, isIPv4, isIPv6, isPrivateName } from '@/patterns'
import { t as translate } from '@/i18n'

/** What decides which hosts can be admin hosts here. */
export interface HostRules {
  /** Eigenpost runs the mail server: its web server takes names only. */
  bundled: boolean
  /** Hosts the webmail answers on (its address's, and the mail host setup runs on beside Eigenpost's own server). */
  webmailHosts: readonly string[]
}

/** The host of a webmail address, `null` without one. */
export function hostOf(url: string | null | undefined): string | null {
  if (!url) return null
  try {
    return new URL(url).hostname.toLowerCase().replace(/^\[(.*)\]$/, '$1')
  } catch {
    return null
  }
}

export function validFor(rules: HostRules): (value: string) => boolean {
  return rules.bundled ? isHostName : isAdminHost
}

/** The host in use can be an admin host: it isn't the webmail's, and it is a name where one is needed. */
function hereCanBeAdminHost(rules: HostRules): boolean {
  const here = currentHost()
  return validFor(rules)(here) && !rules.webmailHosts.includes(here)
}

/**
 * The hosts to start setup with: those already set, else `admin.<domain>`, and the host in use when it
 * can be one. Beside the mail server Eigenpost installed, setup runs on the mail host, which is the
 * webmail's: it is never added there.
 */
export function startingHosts(existing: readonly string[], domain: string, rules: HostRules): string[] {
  const here = currentHost()
  const base = (existing.length > 0 ? [...existing] : domain === '' ? [] : [`admin.${domain}`]).filter(validFor(rules))
  return hereCanBeAdminHost(rules) && !base.includes(here) ? [...base, here] : base
}

/** The host in use, when a list without it would stop the admin app opening here and it could be listed. */
export function leftOutHost(hosts: readonly string[], rules: HostRules): string | null {
  const here = currentHost()
  return hosts.includes(here) || !hereCanBeAdminHost(rules) ? null : here
}

/** The admin app on `host`, on this page's scheme and port. */
export function hostUrl(host: string): string {
  const { protocol, port } = window.location
  return `${protocol}//${isIPv6(host) ? `[${host}]` : host}${port ? `:${port}` : ''}/`
}

export type Reach = 'checking' | 'yes' | 'no'

/**
 * Asks `host` whether it reaches this server, without credentials: any answer from its health route
 * means the name resolves and the server is there; no answer within a few seconds means not yet.
 */
export async function reaches(host: string): Promise<boolean> {
  try {
    await fetch(`${hostUrl(host)}healthz`, { mode: 'no-cors', credentials: 'omit', cache: 'no-store', signal: AbortSignal.timeout(5000) })
    return true
  } catch (err) {
    console.info(`Admin host ${host} not reachable yet`, err)
    return false
  }
}

/** Each host's reach, checked when the list changes and again on `round`. */
export function useReach(hosts: readonly string[], round = 0): Record<string, Reach> {
  const [reach, setReach] = useState<Record<string, Reach>>({})
  const key = hosts.join(' ')
  useEffect(() => {
    let current = true
    const list = key === '' ? [] : key.split(' ')
    for (const host of list) {
      void reaches(host).then((ok) => {
        if (current) setReach((previous) => ({ ...previous, [host]: ok ? 'yes' : 'no' }))
      })
    }
    return () => {
      current = false
    }
  }, [key, round])
  return Object.fromEntries(hosts.map((host) => [host, reach[host] ?? 'checking']))
}

/**
 * What a name points at in public DNS: still being looked up, the check failed, a name public DNS has
 * no say in (`private`), or the server's answer.
 */
export type Dns = 'checking' | 'failed' | 'private' | AdminHostCheck

/** A name only this machine or a private network resolves, which public DNS never finds. */
function privateName(host: string): boolean {
  return !isIPv4(host) && !isIPv6(host) && isPrivateName(host)
}

/** The hosts worth asking public DNS about: ones an admin host can be, private names left out. */
function publicHosts(hosts: readonly string[]): string[] {
  return hosts.filter((host) => isAdminHost(host) && !privateName(host))
}

/** The server checks at most this many names at once. */
const MAX_DNS_CHECKS = 20

/** Each host's DNS answer, asked of the server when the list changes and again on `round`. */
export function useDns(hosts: readonly string[], round = 0): Record<string, Dns> {
  const [answers, setAnswers] = useState<{ key: string; round: number; dns: Record<string, Dns> } | null>(null)
  // The server refuses the whole list over one name it doesn't take, so only names an admin host can be are sent.
  const key = publicHosts(hosts).slice(0, MAX_DNS_CHECKS).join(' ')
  useEffect(() => {
    if (key === '') return
    let current = true
    const list = key.split(' ')
    checkAdminHosts(list).then(
      (results) => {
        if (!current) return
        const dns: Record<string, Dns> = Object.fromEntries(list.map((host) => [host, 'failed' as Dns]))
        for (const result of results) dns[result.host] = result
        setAnswers({ key, round, dns })
      },
      (err: unknown) => {
        console.warn('Admin host DNS check failed', err)
        if (current) setAnswers({ key, round, dns: Object.fromEntries(list.map((host) => [host, 'failed' as Dns])) })
      },
    )
    return () => {
      current = false
    }
  }, [key, round])
  const fresh = answers !== null && answers.key === key && answers.round === round ? answers.dns : {}
  const asked = new Set(key === '' ? [] : key.split(' '))
  // A name past the ones the server checks at once, or one no admin host can be, is never asked about: not checked, rather than checking forever.
  return Object.fromEntries(
    hosts.map((host): [string, Dns] => [host, privateName(host) ? 'private' : (fresh[host] ?? (asked.has(host) ? 'checking' : 'failed'))]),
  )
}

/** The host a refusal's `field` (`hosts[i]`) points at, in the list as sent. */
function hostAt(field: string | undefined, sent: readonly string[]): string | null {
  const match = /^hosts\[(\d+)\]$/.exec(field ?? '')
  return match === null ? null : (sent[Number(match[1])] ?? null)
}

/** A failed save of the addresses in plain words, naming the address it was about; the server's own message is never shown. */
export function hostsErrorText(err: unknown, sent: readonly string[]): string {
  if (err instanceof TypeError) return translate('auth.errors.serverUnreachable')
  if (!(err instanceof ApiError)) return translate('admin.settings.saveFailed')
  const host = hostAt(err.field, sent)
  // The shared error type doesn't list the codes only this route answers.
  const code: string | undefined = err.code
  switch (code) {
    case 'host_in_use':
      return host === null ? translate('admin.setup.hosts.someInUse') : translate('admin.setup.hosts.inUse', { host })
    case 'invalid_request':
      return host === null ? translate('admin.settings.saveFailed') : translate('admin.setup.hosts.invalid', { host })
    case 'web_server_refused':
      return translate('admin.setup.hosts.refused')
    case 'webmail_site_missing':
      return translate('admin.setup.hosts.webmailSiteMissing')
    case 'mail_server_unavailable':
      return translate('admin.mailServerUnavailable')
    case 'administrator_required':
      return translate('admin.setup.hosts.administratorRequired')
    default:
      return translate('admin.settings.saveFailed')
  }
}
