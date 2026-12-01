/**
 * What decides the admin app's addresses: which hosts can be one here, which to start setup with, the
 * host in use that a list leaves out, and whether a host already reaches this server, asked of the
 * host itself.
 */
import { useEffect, useState } from 'react'
import { currentHost, isAdminHost, isHostName, isIPv6 } from '@/patterns'

/** What decides which hosts can be admin hosts here. */
export interface HostRules {
  /** Imapio runs the mail server: its web server takes names only. */
  bundled: boolean
  /** Hosts the webmail answers on (its address's, and the mail host setup runs on beside Imapio's own server). */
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
 * can be one. Beside the mail server Imapio installed, setup runs on the mail host, which is the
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

