import { afterEach, describe, expect, it } from 'vitest'
import { sidebarOpenFromCookie } from '@/lib/sidebar-state'
import { installMatchMedia, type MatchMediaControl } from '@/test-utils/match-media'

function setCookies(...cookies: string[]) {
  for (const cookie of cookies) {
    document.cookie = `${cookie}; path=/`
  }
}

afterEach(() => {
  for (const part of document.cookie.split(';')) {
    const name = part.split('=')[0].trim()
    if (name) {
      document.cookie = `${name}=; path=/; max-age=0`
    }
  }
})

describe('sidebarOpenFromCookie', () => {
  it('is collapsed when there is no cookie', () => {
    expect(sidebarOpenFromCookie()).toBe(false)
  })

  it('is expanded when the cookie says true', () => {
    setCookies('sidebar_state=true')
    expect(sidebarOpenFromCookie()).toBe(true)
  })

  it('is collapsed when the cookie says false', () => {
    setCookies('sidebar_state=false')
    expect(sidebarOpenFromCookie()).toBe(false)
  })

  it('finds the cookie among others', () => {
    setCookies('theme=dark', 'sidebar_state=true', 'lang=en')
    expect(sidebarOpenFromCookie()).toBe(true)
  })

  it('is collapsed for a malformed value', () => {
    for (const value of ['yes', 'TRUE', 'true1', '', '%E0%A4%A']) {
      setCookies(`sidebar_state=${value}`)
      expect(sidebarOpenFromCookie()).toBe(false)
    }
  })

  it('ignores a cookie whose name only contains sidebar_state', () => {
    setCookies('old_sidebar_state=true', 'sidebar_state_x=true')
    expect(sidebarOpenFromCookie()).toBe(false)
  })
})

describe('sidebarOpenFromCookie by width (spec 019 R17)', () => {
  let media: MatchMediaControl | null = null

  afterEach(() => {
    media?.restore()
    media = null
  })

  it.each([
    [1024, true],
    [1920, true],
    [1023, false],
    [768, false],
    [390, false],
  ])('with no cookie at %i px is open: %s', (width, open) => {
    media = installMatchMedia(width)
    expect(sidebarOpenFromCookie()).toBe(open)
  })

  it('the person’s choice wins over the width', () => {
    media = installMatchMedia(1920)
    setCookies('sidebar_state=false')
    expect(sidebarOpenFromCookie()).toBe(false)

    media.setWidth(390)
    setCookies('sidebar_state=true')
    expect(sidebarOpenFromCookie()).toBe(true)
  })
})
