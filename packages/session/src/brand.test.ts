import { afterEach, describe, expect, it, vi } from 'vitest'
import { brand, clearSignedInBrand, setSignedInBrand, type Brand } from './brand'

const signedIn: Brand = { name: 'Example Co', logoUrl: '/brand/logo/abc', light: null, dark: null }
const host: Brand = { name: 'Host Co', light: null, dark: null }

afterEach(() => {
  localStorage.clear()
  delete window.eigenpostBrand
  delete window.eigenpostHostBrand
  delete window.eigenpostApplyBrand
})

describe('brand', () => {
  it('is the default with nothing applied', () => {
    expect(brand.name).toBe('Eigenpost')
    expect(brand.logoUrl).toBeUndefined()
  })

  it('applies the signed-in brand and keeps a copy for the next load', () => {
    const apply = vi.fn((next: Brand | null) => {
      window.eigenpostBrand = next
    })
    window.eigenpostApplyBrand = apply
    setSignedInBrand(signedIn)
    expect(apply).toHaveBeenCalledWith(signedIn)
    expect(brand.name).toBe('Example Co')
    expect(JSON.parse(localStorage.getItem('imapio-brand') ?? 'null')).toEqual(signedIn)
  })

  it('goes back to the address brand on sign-out and forgets the copy', () => {
    window.eigenpostHostBrand = host
    setSignedInBrand(signedIn)
    clearSignedInBrand()
    expect(brand.name).toBe('Host Co')
    expect(localStorage.getItem('imapio-brand')).toBeNull()
  })

  it('falls back to the address brand when the domain has none', () => {
    window.eigenpostHostBrand = host
    setSignedInBrand(null)
    expect(brand.name).toBe('Host Co')
  })
})

describe('brand choice: address brand x person brand', () => {
  const person: Brand = { name: 'Person Co', light: null, dark: null }
  const earlier: Brand = { name: 'Earlier Co', light: null, dark: null }

  // One row per line of docs/api/pages-and-branding.md#test-vectors-brand-choice. "No one signed in" is the sign-out call,
  // which forgets the copy; on a page load before sign-in the stored copy is read by /brand.js, which covers those rows.
  const rows: {
    row: string
    host: Brand | null
    signedIn: 'none' | Brand | null
    shown: Brand | null
    stored: Brand | null
  }[] = [
    { row: 'branded address, no one signed in', host, signedIn: 'none', shown: host, stored: null },
    { row: 'branded address, person with another brand', host, signedIn: person, shown: person, stored: person },
    { row: 'branded address, person without a brand', host, signedIn: null, shown: host, stored: null },
    { row: 'unbranded address, person with a brand', host: null, signedIn: person, shown: person, stored: person },
    { row: 'unbranded address, person without a brand', host: null, signedIn: null, shown: null, stored: null },
  ]

  it.each(rows)('$row', ({ host: hostBrand, signedIn: who, shown, stored }) => {
    localStorage.setItem('imapio-brand', JSON.stringify(earlier))
    window.eigenpostHostBrand = hostBrand
    const apply = vi.fn((next: Brand | null) => {
      window.eigenpostBrand = next
    })
    window.eigenpostApplyBrand = apply

    if (who === 'none') clearSignedInBrand()
    else setSignedInBrand(who)

    expect(apply).toHaveBeenCalledTimes(1)
    expect(apply).toHaveBeenCalledWith(shown)
    const kept = localStorage.getItem('imapio-brand')
    expect(kept === null ? null : JSON.parse(kept)).toEqual(stored)
  })

  it('shows the person brand at an unbranded address and replaces an earlier copy', () => {
    localStorage.setItem('imapio-brand', JSON.stringify(earlier))
    window.eigenpostHostBrand = null
    setSignedInBrand(person)
    expect(brand.name).toBe('Person Co')
    expect(JSON.parse(localStorage.getItem('imapio-brand') ?? 'null')).toEqual(person)
  })

  it('is the default when an unbranded address has nothing to show', () => {
    window.eigenpostHostBrand = null
    setSignedInBrand(null)
    expect(brand.name).toBe('Eigenpost')
  })
})
