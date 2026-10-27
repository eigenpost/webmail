import { describe, expect, it } from 'vitest'
import { baseSubject } from '@/lib/subject'

describe('baseSubject (specs/022 contracts/ui.md test vectors)', () => {
  it.each(['Re: Re: Plan', 'Fwd: Plan', 'AW: Plan'])('%s reads Plan', (subject) => {
    expect(baseSubject(subject)).toBe('Plan')
  })

  it.each([
    ['Re[2]: Plan', 'Plan'],
    ['FW: Re: Plan', 'Plan'],
    ['re:Plan', 'Plan'],
    ['  RE :  Plan  ', 'Plan'],
    ['SV: VS: WG: TR: Antw: Plan', 'Plan'],
  ])('removes other reply and forward prefixes: %s', (subject, expected) => {
    expect(baseSubject(subject)).toBe(expected)
  })

  it.each([
    ['Plan', 'Plan'],
    ['Plan: Re: notes', 'Plan: Re: notes'],
    ['Reply needed', 'Reply needed'],
    ['Fwdx: Plan', 'Fwdx: Plan'],
    ['', ''],
  ])('keeps a subject without a leading prefix: %j', (subject, expected) => {
    expect(baseSubject(subject)).toBe(expected)
  })
})
