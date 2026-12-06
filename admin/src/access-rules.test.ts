/** The vectors of the access contract, as the admin app can decide them: services by their known domains only. */
import { describe, expect, it } from 'vitest'
import type { AccessRule } from '@eigenpost/api/types'
import { decide, serviceOf } from '@/access-rules'

const rule = (match: string, signIn: boolean, addAccount: boolean): AccessRule => ({ match, signIn, addAccount })

const RULES = [
  rule('own', true, true),
  rule('service:google', false, true),
  rule('example.net', true, true),
  rule('bob@example.org', false, false),
  rule('*', false, false),
]
const OWN = ['example.org']

describe('decide', () => {
  it.each([
    ['alice@example.org', true, true, 'own'],
    ['Alice@Example.ORG', true, true, 'own'],
    ['bob@example.org', false, false, 'bob@example.org'],
    ['alice@sub.example.org', false, false, '*'],
    ['alice@example.net', true, true, 'example.net'],
    ['alice@gmail.com', false, true, 'service:google'],
    ['alice@example.edu', false, false, '*'],
    ['alice', false, false, '*'],
  ])('%s: sign in %s, add %s, by %s', (address, signIn, add, by) => {
    const signInDecision = decide(RULES, address, 'signIn', OWN)
    const addDecision = decide(RULES, address, 'addAccount', OWN)
    expect(signInDecision?.allowed).toBe(signIn)
    expect(addDecision?.allowed).toBe(add)
    expect(RULES[signInDecision?.index ?? -1]?.match).toBe(by)
  })

  it('lets a domain beat the service, and a refusal win between rules equally specific', () => {
    expect(decide([...RULES, rule('gmail.com', true, true)], 'alice@gmail.com', 'signIn', OWN)?.allowed).toBe(true)
    const refused = decide([...RULES, rule('example.org', false, false)], 'alice@example.org', 'signIn', OWN)
    expect(refused).toEqual({ index: 5, allowed: false })
  })
})

describe('serviceOf', () => {
  it.each([
    ['gmail.com', 'google'],
    ['hotmail.co.uk', 'microsoft'],
    ['live.nl', 'microsoft'],
    ['yahoo.co.jp', 'yahoo'],
    ['yahoo.com.br', 'yahoo'],
    ['zohomail.eu', 'zoho'],
    ['gmx.de', 'gmx'],
    ['yahoo.example.com', null],
    ['notgmail.com', null],
  ])('%s: %s', (domain, service) => {
    expect(serviceOf(domain, [])).toBe(service)
  })
})
