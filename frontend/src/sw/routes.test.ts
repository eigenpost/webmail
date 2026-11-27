/** Which requests the worker answers, and how. */
import { describe, expect, it } from 'vitest'
import { ruleFor, type RouteRequest } from './routes'

const ORIGIN = 'https://mail.example.com'

function get(path: string, mode = 'no-cors'): RouteRequest {
  return { url: `${ORIGIN}${path}`, mode, method: 'GET' }
}

describe('ruleFor', () => {
  it.each([
    ['/mail', 'navigate'],
    ['/', 'navigate'],
    ['/compose?mailto=mailto%3Aalice%40example.com', 'navigate'],
    ['/settings/reading', 'navigate'],
  ])('answers the page load %s network first', (path, rule) => {
    expect(ruleFor(get(path, 'navigate'), ORIGIN)).toBe(rule)
  })

  it('serves built files from the store first', () => {
    expect(ruleFor(get('/assets/index-abc123.js'), ORIGIN)).toBe('precached')
    expect(ruleFor(get('/assets/de-abc123.js', 'cors'), ORIGIN)).toBe('precached')
  })

  it('answers the brand script network first', () => {
    expect(ruleFor(get('/brand.js'), ORIGIN)).toBe('brand-script')
  })

  it.each([
    '/brand/logo/abc123',
    '/brand/icon/abc123',
    '/icons/icon-192.png',
    '/icons/icon-maskable-512.png',
    '/theme-init.js',
    '/favicon.svg',
    '/apple-touch-icon.png',
  ])('keeps %s on first use', (path) => {
    expect(ruleFor(get(path), ORIGIN)).toBe('kept')
  })

  it.each(['/api/session', '/api/accounts/a1/folders', '/api', '/sw.js', '/robots.txt', '/apifoo'])(
    'leaves %s to the browser',
    (path) => {
      expect(ruleFor(get(path), ORIGIN)).toBe('pass')
    },
  )

  it('leaves the manifest to the browser', () => {
    expect(ruleFor(get('/manifest.webmanifest'), ORIGIN)).toBe('pass')
    expect(ruleFor(get('/manifest.webmanifest', 'navigate'), ORIGIN)).toBe('pass')
  })

  it('leaves an API address opened in a tab to the server', () => {
    expect(ruleFor(get('/api/session', 'navigate'), ORIGIN)).toBe('pass')
    expect(ruleFor(get('/api', 'navigate'), ORIGIN)).toBe('pass')
  })

  it.each(['POST', 'PUT', 'DELETE', 'HEAD'])('leaves a %s to the browser', (method) => {
    expect(ruleFor({ ...get('/assets/index-abc123.js'), method }, ORIGIN)).toBe('pass')
    expect(ruleFor({ ...get('/mail', 'navigate'), method }, ORIGIN)).toBe('pass')
  })

  it('leaves another origin to the browser', () => {
    expect(ruleFor({ url: 'https://cdn.example.org/assets/index.js', mode: 'cors', method: 'GET' }, ORIGIN)).toBe('pass')
    expect(ruleFor({ url: 'https://example.net/mail', mode: 'navigate', method: 'GET' }, ORIGIN)).toBe('pass')
    expect(ruleFor({ url: 'http://mail.example.com/assets/index.js', mode: 'cors', method: 'GET' }, ORIGIN)).toBe('pass')
  })

  it('leaves an unparseable address to the browser', () => {
    expect(ruleFor({ url: 'not a url', mode: 'navigate', method: 'GET' }, ORIGIN)).toBe('pass')
  })
})
