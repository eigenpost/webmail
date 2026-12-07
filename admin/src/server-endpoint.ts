/** A server's host, port and security: their usual ports, names and how one is written out. */
import type { MailServer, MailServerPart, ServerEndpoint, ServerSecurity } from '@eigenpost/api/types'
import { useT, type TranslationKey } from '@/i18n'

export const USUAL_PORTS: Record<MailServerPart, Record<ServerSecurity, number>> = {
  imap: { tls: 993, starttls: 143, none: 143 },
  smtp: { tls: 465, starttls: 587, none: 25 },
  sieve: { tls: 4190, starttls: 4190, none: 4190 },
}

export const PART_NAME: Record<MailServerPart, TranslationKey> = {
  imap: 'admin.server.imap',
  smtp: 'admin.server.smtp',
  sieve: 'admin.server.sieve',
}

export function emptyEndpoint(part: MailServerPart): ServerEndpoint {
  return { host: '', port: USUAL_PORTS[part].tls, tls: 'tls' }
}

export function emptyServer(): MailServer {
  return { imap: emptyEndpoint('imap'), smtp: emptyEndpoint('smtp'), sieve: null }
}

/** `imap.example.com:993 · TLS`. */
export function endpointText(endpoint: ServerEndpoint, securityLabel: (security: ServerSecurity) => string): string {
  return `${endpoint.host}:${endpoint.port} · ${securityLabel(endpoint.tls)}`
}

export function useSecurityLabel(): (security: ServerSecurity) => string {
  const t = useT()
  return (security) =>
    security === 'tls' ? t('admin.server.tls') : security === 'starttls' ? t('admin.server.starttls') : t('admin.server.plain')
}

/** Every field filled in: a host and a port in range. */
export function endpointComplete(endpoint: ServerEndpoint): boolean {
  return endpoint.host.trim() !== '' && endpointPortValid(endpoint)
}

export function endpointPortValid(endpoint: ServerEndpoint): boolean {
  return Number.isInteger(endpoint.port) && endpoint.port > 0 && endpoint.port < 65536
}
