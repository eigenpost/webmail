/**
 * The lint rule that keeps layout classes logical, so right-to-left pages mirror. The physical
 * samples live in a JSON file: written here, the rule would flag the test itself.
 */
import { describe, expect, it } from 'vitest'
import plugin, { logicalClass } from '../scripts/oxlint-logical-classes.ts'
import samples from '@/test-utils/logical-class-samples.json'

describe('logicalClass', () => {
  it.each(samples.flagged)('flags %s, to be %s', (physical, logical) => {
    expect(logicalClass(physical)).toBe(logical)
  })

  it.each(samples.logical)('allows the logical %s', (token) => {
    expect(logicalClass(token)).toBeNull()
  })

  // Centring lands in the middle either way.
  it.each(samples.centring)('allows the centring %s', (token) => {
    expect(logicalClass(token)).toBeNull()
  })

  // A popup's own side, as the library reports it, is physical by nature.
  it.each(samples.popupSide)('allows %s under a popup side', (token) => {
    expect(logicalClass(token)).toBeNull()
  })

  it.each(samples.unrelated)('leaves %s alone', (token) => {
    expect(logicalClass(token)).toBeNull()
  })
})

describe('logical-classes rule', () => {
  const create = plugin.rules['logical-classes'].create

  function reports(visit: (visitors: ReturnType<typeof create>) => void): string[] {
    const messages: string[] = []
    visit(create({ report: ({ message }) => messages.push(message) }))
    return messages
  }

  it('reports each physical class in a string literal', () => {
    const messages = reports((visitors) => visitors.Literal({ type: 'Literal', value: samples.literal }))
    expect(messages).toHaveLength(2)
    expect(messages[0]).toContain(`"${samples.flagged[0][0]}"`)
    expect(messages[0]).toContain(samples.flagged[0][1])
    expect(messages[1]).toContain(`"${samples.flagged[9][0]}"`)
  })

  it('reports in template literals', () => {
    const messages = reports((visitors) =>
      visitors.TemplateElement({ type: 'TemplateElement', value: { raw: samples.template, cooked: samples.template } }),
    )
    expect(messages).toEqual([expect.stringContaining('border-e')])
  })

  it('ignores words that are not classes and values that are not strings', () => {
    expect(reports((visitors) => visitors.Literal({ type: 'Literal', value: 'Move left' }))).toEqual([])
    expect(reports((visitors) => visitors.Literal({ type: 'Literal', value: 42 }))).toEqual([])
  })
})
