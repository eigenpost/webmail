import { afterEach, describe, expect, it, vi } from 'vitest'
import { brand, clearSignedInBrand, setSignedInBrand, type Brand } from '@/lib/brand'

const signedIn: Brand = { name: 'Example Co', logoUrl: '/brand/logo/abc', light: null, dark: null }
const host: Brand = { name: 'Host Co', light: null, dark: null }

afterEach(() => {
  localStorage.clear()
  delete window.imapioBrand
  delete window.imapioHostBrand
  delete window.imapioApplyBrand
})

describe('brand', () => {
  it('is the default with nothing applied', () => {
    expect(brand.name).toBe('Imapio')
    expect(brand.logoUrl).toBeUndefined()
  })

  it('applies the signed-in brand and keeps a copy for the next load', () => {
    const apply = vi.fn((next: Brand | null) => {
      window.imapioBrand = next
    })
    window.imapioApplyBrand = apply
    setSignedInBrand(signedIn)
    expect(apply).toHaveBeenCalledWith(signedIn)
    expect(brand.name).toBe('Example Co')
    expect(JSON.parse(localStorage.getItem('imapio-brand') ?? 'null')).toEqual(signedIn)
  })

  it('goes back to the address brand on sign-out and forgets the copy', () => {
    window.imapioHostBrand = host
    setSignedInBrand(signedIn)
    clearSignedInBrand()
    expect(brand.name).toBe('Host Co')
    expect(localStorage.getItem('imapio-brand')).toBeNull()
  })

  it('falls back to the address brand when the domain has none', () => {
    window.imapioHostBrand = host
    setSignedInBrand(null)
    expect(brand.name).toBe('Host Co')
  })
})
