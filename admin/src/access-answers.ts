/**
 * The plain answers the Access page and a domain's Access page ask, read from and written to the rules. An answer is what
 * the organization row (`own`) and Everything else (`*`) say. Every other row, a service or an address or domain, is
 * on a question's list only while it says something other than Everything else for that question; a row that says
 * the same follows Everything else when an answer changes it, so the lists keep only what differs.
 */import type { AccessAddRule, AccessRule } from '@eigenpost/api/types'

/** Who may sign in. */
export type SignInAnswer = 'organization' | 'listed' | 'anyone'
/** What accounts people may add. */
export type AddAnswer = 'any' | 'organization' | 'nothing'

export const isService = (match: string) => match.startsWith('service:')

type Uses = Pick<AccessAddRule, 'match' | 'addAccount'> & { signIn?: boolean }

export function signInAnswer(rules: readonly AccessRule[]): SignInAnswer | null {
  const own = rules.find((rule) => rule.match === 'own')
  const rest = rules.find((rule) => rule.match === '*')
  if (rest === undefined) return null
  if (rest.signIn) return own === undefined || own.signIn ? 'anyone' : null
  return own?.signIn === true ? 'organization' : 'listed'
}

export function applySignIn(rules: readonly AccessRule[], answer: SignInAnswer): AccessRule[] {
  const rest = rules.find((rule) => rule.match === '*')
  return rules.map((rule) => {
    if (rule.match === 'own') return { ...rule, signIn: answer !== 'listed' }
    if (rule.match === '*' || rule.signIn === rest?.signIn) return { ...rule, signIn: answer === 'anyone' }
    return rule
  })
}

export function addAnswer(rules: ReadonlyArray<Pick<AccessAddRule, 'match' | 'addAccount'>>): AddAnswer | null {
  const own = rules.find((rule) => rule.match === 'own')
  const rest = rules.find((rule) => rule.match === '*')
  if (rest === undefined) return null
  if (rest.addAccount) return own === undefined || own.addAccount ? 'any' : null
  return own?.addAccount === true ? 'organization' : 'nothing'
}

export function applyAdd<R extends Uses>(rules: readonly R[], answer: AddAnswer): R[] {
  const rest = rules.find((rule) => rule.match === '*')
  return rules.map((rule) => {
    if (rule.match === 'own') return { ...rule, addAccount: answer !== 'nothing' }
    if (rule.match === '*' || rule.addAccount === rest?.addAccount) return { ...rule, addAccount: answer === 'any' }
    return rule
  })
}

/** A question's field on a rule. */
export type ListField = 'signIn' | 'addAccount'

type Row = { match: string; addAccount: boolean; signIn?: boolean }

/** The rows on a question's list: every one but the organization and Everything else that differs from Everything else. */
export function listOf<R extends Row>(rules: readonly R[], field: ListField): R[] {
  const rest = rules.find((rule) => rule.match === '*')
  return rules.filter((rule) => rule.match !== 'own' && rule.match !== '*' && rest !== undefined && rule[field] !== rest[field])
}

/** Puts a match on a question's list: an existing row changes that question only; a new one says the same as Everything else otherwise. */
export function addToList<R extends Row>(rules: readonly R[], field: ListField, match: string): R[] {
  const rest = rules.find((rule) => rule.match === '*')
  if (rest === undefined) return [...rules]
  const differs = !rest[field]
  if (rules.some((rule) => rule.match === match)) return rules.map((rule) => (rule.match === match ? { ...rule, [field]: differs } : rule))
  const at = rules.indexOf(rest)
  return [...rules.slice(0, at), { ...rest, match, [field]: differs }, ...rules.slice(at)]
}

/** Takes a match off a question's list; an address or domain that then says nothing of its own is dropped. */
export function removeFromList<R extends Row>(rules: readonly R[], field: ListField, match: string): R[] {
  const rest = rules.find((rule) => rule.match === '*')
  if (rest === undefined) return [...rules]
  return rules
    .map((rule) => (rule.match === match ? { ...rule, [field]: rest[field] } : rule))
    .filter((rule) => rule.match !== match || isBuiltInMatch(rule.match) || rule.addAccount !== rest.addAccount || rule.signIn !== rest.signIn)
}

const isBuiltInMatch = (match: string) => match === 'own' || match === '*' || isService(match)

/** Each question's list as it stood on each side of Everything else, kept while an answer changes back and forth. */
export type ListMemory = Partial<Record<ListField, Partial<Record<'on' | 'off', string[]>>>>

/**
 * Applies an answer without losing a list. A list means the opposite once Everything else flips (an allowlist
 * becomes a blocklist), so its entries can't carry over; they're kept for that side instead, and the side being
 * returned to gets back what it held.
 */
export function reanswer<R extends Row>(rules: readonly R[], next: readonly R[], field: ListField, memory: ListMemory): { rules: R[]; memory: ListMemory } {
  const before = rules.find((rule) => rule.match === '*')?.[field]
  const after = next.find((rule) => rule.match === '*')?.[field]
  if (before === undefined || after === undefined || before === after) return { rules: [...next], memory }
  const side = (value: boolean) => (value ? 'on' : 'off')
  const kept = { ...memory, [field]: { ...memory[field], [side(before)]: listOf(rules, field).map((rule) => rule.match) } }
  let restored = [...next]
  for (const match of memory[field]?.[side(after)] ?? []) restored = addToList(restored, field, match)
  return { rules: restored, memory: kept }
}
