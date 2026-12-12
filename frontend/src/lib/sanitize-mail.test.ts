import { describe, expect, it } from 'vitest'
import {
  buildCsp,
  buildMailDocument,
  findCidReferences,
  mailAppearance,
  normalizeCid,
  quoteForSending,
  sanitizeMail,
  setsColours,
} from '@/lib/sanitize-mail'

const parse = (html: string) => new DOMParser().parseFromString(html, 'text/html')

/** A remote URL anywhere in the output that could load: attributes and `<style>` text. */
function remoteLeft(html: string): string[] {
  const doc = parse(html)
  const found: string[] = []
  const remote = /(?:https?:)?\/\/example\.(?:com|org|net)/i
  for (const el of doc.querySelectorAll('*')) {
    const tag = el.nodeName.toLowerCase()
    for (const attr of el.attributes) {
      if (attr.name.startsWith('data-eigenpost-')) continue
      // Following a link is navigation, not a load.
      if ((tag === 'a' || tag === 'area') && (attr.name === 'href' || attr.name === 'xlink:href')) continue
      if (remote.test(attr.value)) found.push(`<${tag} ${attr.name}="${attr.value}">`)
    }
    if (tag === 'style' && remote.test(el.textContent ?? '')) found.push(`<style>${el.textContent}</style>`)
  }
  return found
}

const EXECUTABLE_TAGS = [
  'script',
  'noscript',
  'form',
  'input',
  'button',
  'select',
  'textarea',
  'iframe',
  'frame',
  'object',
  'embed',
  'applet',
  'base',
  'meta',
]

/** Anything that could run, submit, frame or redirect. */
function executableLeft(html: string): string[] {
  const doc = parse(html)
  const found: string[] = []
  for (const el of doc.querySelectorAll('*')) {
    const tag = el.nodeName.toLowerCase()
    if (EXECUTABLE_TAGS.includes(tag)) found.push(`<${tag}>`)
    for (const attr of el.attributes) {
      if (/^on/i.test(attr.name)) found.push(`${tag}[${attr.name}]`)
      if (/^\s*(?:javascript|vbscript):/i.test(attr.value)) found.push(`${tag}[${attr.name}=${attr.value}]`)
      if ((tag === 'a' || tag === 'area') && /href$/.test(attr.name) && /^\s*data:/i.test(attr.value)) {
        found.push(`${tag}[${attr.name}=${attr.value}]`)
      }
    }
  }
  return found
}

/** A blocked reference: the element (first match), the attribute moved aside, its value. */
type Held = [selector: string, attr: string, value: string]

interface RemoteCase {
  name: string
  html: string
  count: number
  held: Held[]
}

const heldName = (attr: string) => `data-eigenpost-${attr.replace(':', '-')}`

const REMOTE_CASES: RemoteCase[] = [
  {
    name: '<img src>',
    html: '<img src="https://example.com/a.png" alt="a">',
    count: 1,
    held: [['img', 'src', 'https://example.com/a.png']],
  },
  {
    name: 'protocol-relative and upper-case, padded src',
    html: '<img id="a" src="//example.com/a.png"><img id="b" src="  HTTP://example.org/b.png">',
    count: 2,
    held: [
      ['#a', 'src', '//example.com/a.png'],
      ['#b', 'src', '  HTTP://example.org/b.png'],
    ],
  },
  {
    name: '<img srcset>',
    html: '<img srcset="https://example.com/a.png 1x, https://example.com/b.png 2x">',
    count: 1,
    held: [['img', 'srcset', 'https://example.com/a.png 1x, https://example.com/b.png 2x']],
  },
  {
    name: '<picture><source srcset>',
    html: '<picture><source srcset="https://example.com/a.webp"><img src="data:image/png;base64,QQ=="></picture>',
    count: 1,
    held: [['source', 'srcset', 'https://example.com/a.webp']],
  },
  {
    name: '<video poster>, <video src>, <source src>',
    html: '<video poster="https://example.com/p.png" src="https://example.com/v.mp4"><source src="https://example.net/v.webm"></video>',
    count: 3,
    held: [
      ['video', 'poster', 'https://example.com/p.png'],
      ['video', 'src', 'https://example.com/v.mp4'],
      ['source', 'src', 'https://example.net/v.webm'],
    ],
  },
  {
    name: '<audio src>',
    html: '<audio src="https://example.com/a.mp3"></audio>',
    count: 1,
    held: [['audio', 'src', 'https://example.com/a.mp3']],
  },
  {
    name: '<svg><image href> and xlink:href',
    html: '<svg><image id="h" href="https://example.com/h.png"/><image id="x" xlink:href="https://example.com/x.png"/></svg>',
    count: 2,
    held: [
      ['#h', 'href', 'https://example.com/h.png'],
      ['#x', 'xlink:href', 'https://example.com/x.png'],
    ],
  },
  {
    name: 'background= on body, table and td',
    html: '<body background="https://example.com/b.png"><table background="https://example.com/t.png"><tr><td background="//example.org/d.png">x</td></tr></table></body>',
    count: 3,
    held: [
      ['body', 'background', 'https://example.com/b.png'],
      ['table', 'background', 'https://example.com/t.png'],
      ['td', 'background', '//example.org/d.png'],
    ],
  },
  {
    name: '<link rel=stylesheet>',
    html: '<head><link rel="stylesheet" href="https://example.com/s.css"></head><body>x</body>',
    count: 1,
    held: [['link', 'href', 'https://example.com/s.css']],
  },
]

describe('remote references', () => {
  for (const c of REMOTE_CASES) {
    it(`${c.name}: moved aside and counted once`, () => {
      const result = sanitizeMail(c.html)
      expect(result.blockedCount).toBe(c.count)
      expect(remoteLeft(result.html)).toEqual([])
      expect(executableLeft(result.html)).toEqual([])
      const doc = parse(result.html)
      for (const [selector, attr, value] of c.held) {
        const el = doc.querySelector(selector)
        expect(el, selector).not.toBeNull()
        expect(el?.getAttribute(heldName(attr))).toBe(value.trim())
        // Gone, or (img src) a data: placeholder.
        const left = el?.getAttribute(attr)
        if (left !== null && left !== undefined) expect(left).toMatch(/^data:/)
      }
    })

    it(`${c.name}: restored with allowRemote`, () => {
      const result = sanitizeMail(c.html, { allowRemote: true })
      // The count is what was found; the view hides the bar once remote is allowed.
      expect(result.blockedCount).toBe(c.count)
      expect(result.html).not.toContain('data-eigenpost-')
      const doc = parse(result.html)
      for (const [selector, attr, value] of c.held) {
        expect(doc.querySelector(selector)?.getAttribute(attr)).toBe(value.trim())
      }
    })
  }

  it('a blocked <img> keeps its box with a blank data: image; alt is held too', () => {
    const blocked = sanitizeMail('<img src="https://example.com/a.png" alt="Logo" width="10">')
    const img = parse(blocked.html).querySelector('img')
    expect(img?.getAttribute('src')).toMatch(/^data:image\/gif;base64,/)
    expect(img?.hasAttribute('alt')).toBe(false)
    expect(img?.getAttribute('data-eigenpost-alt')).toBe('Logo')
    expect(img?.getAttribute('width')).toBe('10')
    expect(blocked.blockedCount).toBe(1)

    const allowed = parse(sanitizeMail('<img src="https://example.com/a.png" alt="Logo">', { allowRemote: true }).html)
    expect(allowed.querySelector('img')?.getAttribute('alt')).toBe('Logo')
  })

  it('a srcset keeps its data: candidates whole when remote is allowed', () => {
    const srcset = 'https://example.com/a.png 1x, data:image/png;base64,QQ== 2x'
    const blocked = sanitizeMail(`<img srcset="${srcset}">`)
    expect(blocked.blockedCount).toBe(1)
    expect(parse(blocked.html).querySelector('img')?.getAttribute('data-eigenpost-srcset')).toBe(srcset)

    const allowed = sanitizeMail(`<img srcset="${srcset}">`, { allowRemote: true })
    expect(parse(allowed.html).querySelector('img')?.getAttribute('srcset')).toBe(srcset)
  })

  it('a srcset that starts with data: is dropped (by DOMPurify) and not counted', () => {
    const result = sanitizeMail('<img srcset="data:image/png;base64,QQ== 1x, data:image/png;base64,Qg== 2x">')
    expect(result.blockedCount).toBe(0)
    expect(parse(result.html).querySelector('img')?.hasAttribute('srcset')).toBe(false)
  })

  it('the sender cannot plant its own data-eigenpost-* attributes', () => {
    const result = sanitizeMail(
      '<img data-eigenpost-src="https://example.com/planted.png"><div data-eigenpost-style="background:url(https://example.com/p.png)">x</div>',
    )
    expect(result.html).not.toContain('planted')
    expect(result.html).not.toContain('data-eigenpost-')
    expect(result.blockedCount).toBe(0)
  })
})

describe('remote references in CSS', () => {
  it('style="background:url(...)": moved aside, counted, restored', () => {
    const style = "background:url('https://example.com/bg.png') no-repeat; color:red"
    const blocked = sanitizeMail(`<div style="${style}">x</div>`)
    expect(blocked.blockedCount).toBe(1)
    expect(remoteLeft(blocked.html)).toEqual([])
    const div = parse(blocked.html).querySelector('div')
    expect(div?.getAttribute('style')).toBe('background:none no-repeat; color:red')
    expect(div?.getAttribute('data-eigenpost-style')).toBe(style)

    const allowed = sanitizeMail(`<div style="${style}">x</div>`, { allowRemote: true })
    expect(allowed.blockedCount).toBe(1)
    expect(parse(allowed.html).querySelector('div')?.getAttribute('style')).toBe(style)
    expect(allowed.html).not.toContain('data-eigenpost-')
  })

  const css = [
    '@import url("https://example.com/a.css");',
    "@import 'https://example.com/b.css' screen;",
    '@font-face { font-family: x; src: url(https://example.com/f.woff2) format("woff2") }',
    'body { background: url( "//example.org/bg.png" ) }',
    '.d { background: url(data:image/png;base64,QQ==) }',
  ].join('\n')

  it('<style> with @import url(), @import "", @font-face and url(): each counted once', () => {
    const blocked = sanitizeMail(`<style>${css}</style><p>x</p>`)
    expect(blocked.blockedCount).toBe(4)
    expect(remoteLeft(blocked.html)).toEqual([])
    const text = parse(blocked.html).querySelector('style')?.textContent ?? ''
    expect(text).not.toContain('@import')
    expect(text).toContain('src: none format("woff2")')
    expect(text).toContain('background: none')
    expect(text).toContain('url(data:image/png;base64,QQ==)')

    const allowed = sanitizeMail(`<style>${css}</style><p>x</p>`, { allowRemote: true })
    expect(allowed.blockedCount).toBe(4)
    expect(parse(allowed.html).querySelector('style')?.textContent).toBe(css)
  })

  it('<style> inside <svg> is rewritten too', () => {
    const result = sanitizeMail('<svg><style>@import "https://example.com/svg.css"; rect{fill:url(https://example.com/f.svg#g)}</style></svg>')
    expect(result.blockedCount).toBe(2)
    expect(remoteLeft(result.html)).toEqual([])
  })

  it('a non-remote @import is dropped and not counted', () => {
    const result = sanitizeMail('<style>@import "/api/v1/me"; @import url(relative.css);</style>')
    expect(result.blockedCount).toBe(0)
    expect(parse(result.html).querySelector('style')?.textContent ?? '').not.toContain('@import')
  })

  // Known gap: escapes and image-set() strings aren't parsed as CSS. They stay in place
  // uncounted; the CSP (img-src data: only) is what stops them. A change here is meant
  // to be visible.
  it('known gap: CSS escapes and image-set() are not counted; the CSP still forbids them', () => {
    const escaped = 'background:u\\72l(https://example.com/e.png)'
    const imageSet = "background-image:image-set('https://example.com/s.png' 1x)"
    const result = sanitizeMail(`<div id="e" style="${escaped}">e</div><div id="s" style="${imageSet}">s</div>`)
    expect(result.blockedCount).toBe(0)
    const doc = parse(result.html)
    expect(doc.querySelector('#e')?.getAttribute('style')).toBe(escaped)
    expect(doc.querySelector('#s')?.getAttribute('style')).toBe(imageSet)

    const csp = buildCsp({ remote: false })
    expect(csp).toContain('img-src data:;')
    expect(csp).not.toMatch(/https?:/)
  })
})

describe('data: and cid:', () => {
  const cidImages = new Map([['logo@example.com', 'data:image/png;base64,TE9HTw==']])

  it('data: references are kept and not counted', () => {
    const html =
      '<img src="data:image/png;base64,QQ=="><div style="background:url(data:image/gif;base64,Qg==)">x</div><svg><image href="data:image/png;base64,Qw=="/></svg>'
    const result = sanitizeMail(html)
    expect(result.blockedCount).toBe(0)
    const doc = parse(result.html)
    expect(doc.querySelector('img')?.getAttribute('src')).toBe('data:image/png;base64,QQ==')
    expect(doc.querySelector('div')?.getAttribute('style')).toBe('background:url(data:image/gif;base64,Qg==)')
    expect(doc.querySelector('image')?.getAttribute('href')).toBe('data:image/png;base64,Qw==')
  })

  it('cid: is replaced by the fetched image (case-insensitive, <> stripped) and not counted', () => {
    const html =
      '<img id="a" src="cid:Logo@Example.com"><img id="b" srcset="cid:logo@example.com 2x"><div style="background:url(\'cid:%3Clogo@example.com%3E\')">x</div>'
    const result = sanitizeMail(html, { cidImages })
    expect(result.blockedCount).toBe(0)
    const doc = parse(result.html)
    expect(doc.querySelector('#a')?.getAttribute('src')).toBe('data:image/png;base64,TE9HTw==')
    expect(doc.querySelector('#b')?.getAttribute('srcset')).toBe('data:image/png;base64,TE9HTw== 2x')
    expect(doc.querySelector('div')?.getAttribute('style')).toBe('background:url("data:image/png;base64,TE9HTw==")')
  })

  it('a cid: with no matching image is left blank', () => {
    const html =
      '<img src="cid:missing@example.com"><img id="s" srcset="cid:missing@example.com 2x"><div style="background:url(cid:missing@example.com)">x</div>'
    const result = sanitizeMail(html, { cidImages })
    expect(result.blockedCount).toBe(0)
    expect(result.html).not.toContain('cid:')
    const doc = parse(result.html)
    const img = doc.querySelector('img')
    expect(img?.hasAttribute('src')).toBe(false)
    expect(img?.hasAttribute('data-eigenpost-missing')).toBe(true)
    expect(doc.querySelector('#s')?.hasAttribute('srcset')).toBe(false)
    expect(doc.querySelector('div')?.getAttribute('style')).toBe('background:none')
  })

  it('relative and unknown-scheme references are dropped and not counted', () => {
    const result = sanitizeMail(
      '<img id="a" src="/api/v1/me"><img id="b" src="/\\example.com/x.png"><img id="c" src="file:///etc/passwd">',
    )
    expect(result.blockedCount).toBe(0)
    const doc = parse(result.html)
    for (const id of ['#a', '#b', '#c']) expect(doc.querySelector(id)?.hasAttribute('src')).toBe(false)
  })

  it('findCidReferences and normalizeCid', () => {
    expect(findCidReferences('<img src="cid:A@example.com"><img src="cid:a@example.com"><p style="background:url(cid:b%40example.com)">')).toEqual([
      'a@example.com',
      'b@example.com',
    ])
    expect(normalizeCid('<Part1@Example.COM>')).toBe('part1@example.com')
    expect(normalizeCid('%3Cpart1@example.com%3E')).toBe('part1@example.com')
    expect(normalizeCid('bad%E0%A4%A')).toBe('bad%e0%a4%a')
  })
})

describe('removed outright, not counted', () => {
  const cases: { name: string; html: string; gone: string }[] = [
    { name: '<script>', html: '<p>x</p><script>alert(1)</script><script src="https://example.com/s.js"></script>', gone: 'script' },
    {
      name: '<form>, inputs and buttons (incl. input type=image)',
      html: '<form action="https://example.com/post"><input name="q"><input type="image" src="https://example.com/i.png"><select><option>a</option></select><textarea>t</textarea><button formaction="https://example.com/b">Go</button></form>',
      gone: 'form, input, select, option, textarea, button',
    },
    {
      name: '<meta http-equiv=refresh>',
      html: '<head><meta http-equiv="refresh" content="0;url=https://example.com/"></head><body>x</body>',
      gone: 'meta',
    },
    { name: '<base>', html: '<head><base href="https://example.com/"></head><body>x</body>', gone: 'base' },
    { name: '<iframe>', html: '<iframe src="https://example.com/" srcdoc="<script>alert(1)</script>"></iframe>', gone: 'iframe' },
    { name: '<object>', html: '<object data="https://example.com/o.swf"><param name="x" value="y"></object>', gone: 'object, param' },
    { name: '<embed>', html: '<embed src="https://example.com/e.swf">', gone: 'embed' },
    { name: '<applet>', html: '<applet code="X.class" codebase="https://example.com/"></applet>', gone: 'applet' },
    {
      name: '<link> that is not a remote stylesheet',
      html: '<head><link rel="icon" href="https://example.com/i.ico"><link rel="prefetch" href="https://example.com/p"><link rel="dns-prefetch" href="//example.org"><link rel="stylesheet" href="/local.css"></head><body>x</body>',
      gone: 'link',
    },
    {
      name: 'SVG <script> and onload',
      html: '<svg onload="alert(1)"><script>alert(1)</script><script href="https://example.com/s.js"></script><rect onclick="alert(1)"/></svg>',
      gone: 'script',
    },
  ]

  for (const c of cases) {
    it(c.name, () => {
      for (const allowRemote of [false, true]) {
        const result = sanitizeMail(c.html, { allowRemote })
        expect(result.blockedCount).toBe(0)
        expect(executableLeft(result.html)).toEqual([])
        expect(remoteLeft(result.html)).toEqual([])
        expect(parse(result.html).querySelector(c.gone)).toBeNull()
      }
    })
  }

  it('<noscript> goes; its content stays, with remote references held and counted', () => {
    const result = sanitizeMail('<noscript><img src="https://example.com/n.png"></noscript>')
    expect(parse(result.html).querySelector('noscript')).toBeNull()
    expect(parse(result.html).querySelector('img')?.getAttribute('data-eigenpost-src')).toBe('https://example.com/n.png')
    expect(result.blockedCount).toBe(1)
    expect(remoteLeft(result.html)).toEqual([])
  })

  it('inline on* handlers', () => {
    const result = sanitizeMail(
      '<body onload="alert(1)"><img src="data:image/png;base64,QQ==" onerror="alert(1)"><a href="https://example.com" onclick="alert(1)" onmouseover="alert(1)">a</a><div ONFOCUS="alert(1)" tabindex="0">d</div></body>',
    )
    expect(result.blockedCount).toBe(0)
    expect(executableLeft(result.html)).toEqual([])
    expect(result.html).not.toMatch(/\son\w+=/i)
  })

  it('javascript:, vbscript: and data: hrefs are stripped', () => {
    const result = sanitizeMail(
      [
        '<a id="j" href="javascript:alert(1)">j</a>',
        '<a id="J" href=" JaVaScRiPt:alert(1)">J</a>',
        '<a id="t" href="java&#x09;script:alert(1)">t</a>',
        '<a id="v" href="vbscript:msgbox(1)">v</a>',
        '<a id="d" href="data:text/html;base64,PHNjcmlwdD5hbGVydCgxKTwvc2NyaXB0Pg==">d</a>',
        '<svg><a id="s" xlink:href="javascript:alert(1)"><text>s</text></a></svg>',
        '<map><area id="r" href="javascript:alert(1)"></map>',
      ].join(''),
    )
    expect(executableLeft(result.html)).toEqual([])
    const doc = parse(result.html)
    for (const id of ['#j', '#J', '#t', '#v', '#d', '#s', '#r']) {
      const el = doc.querySelector(id)
      expect(el, id).not.toBeNull()
      expect(el?.hasAttribute('href')).toBe(false)
      expect(el?.hasAttribute('xlink:href')).toBe(false)
    }
  })

  it('only http(s), mailto: and tel: links are kept (relative, ftp:, sms:, xmpp: go)', () => {
    const result = sanitizeMail(
      '<a id="r" href="/api/v1/me">r</a><a id="f" href="ftp://example.com/x">f</a><a id="s" href="sms:+15550100">s</a><a id="x" href="xmpp:alice@example.com">x</a>',
    )
    const doc = parse(result.html)
    for (const id of ['#r', '#f', '#s', '#x']) expect(doc.querySelector(id)?.hasAttribute('href'), id).toBe(false)
  })

  it('ping is removed', () => {
    const result = sanitizeMail('<a href="https://example.com" ping="https://example.com/track">a</a>')
    expect(result.html).not.toContain('ping')
    expect(result.blockedCount).toBe(0)
  })
})

describe('links', () => {
  it('every <a> opens in a new tab without opener or referrer', () => {
    const result = sanitizeMail(
      '<a href="https://example.com/a" target="_self" rel="opener">a</a><a href="mailto:alice@example.com">m</a><a href="tel:+15550100">t</a><svg><a href="https://example.org/s"><text>s</text></a></svg><a href="javascript:alert(1)">j</a>',
    )
    const links = [...parse(result.html).querySelectorAll('a')]
    expect(links).toHaveLength(5)
    for (const a of links) {
      expect(a.getAttribute('target')).toBe('_blank')
      expect(a.getAttribute('rel')).toBe('noopener noreferrer')
    }
    expect(links.map((a) => a.getAttribute('href'))).toEqual([
      'https://example.com/a',
      'mailto:alice@example.com',
      'tel:+15550100',
      'https://example.org/s',
      null,
    ])
    expect(result.blockedCount).toBe(0)
  })
})

describe('buildCsp', () => {
  it('without remote: nothing outside data:', () => {
    expect(buildCsp({ remote: false })).toBe(
      "default-src 'none'; img-src data:; style-src 'unsafe-inline'; font-src data:",
    )
  })

  it('with remote: https: http: added to img, style and font only', () => {
    const csp = buildCsp({ remote: true })
    expect(csp).toBe(
      "default-src 'none'; img-src data: https: http:; style-src 'unsafe-inline' https: http:; font-src data: https: http:",
    )
    const directives = Object.fromEntries(
      csp.split(';').map((d) => {
        const [name, ...values] = d.trim().split(/\s+/)
        return [name, values]
      }),
    )
    expect(directives['default-src']).toEqual(["'none'"])
    expect(Object.keys(directives).sort()).toEqual(['default-src', 'font-src', 'img-src', 'style-src'])
    expect(csp).not.toContain('script-src')
    expect(csp).not.toContain('blob:')
  })
})

describe('buildMailDocument', () => {
  const metaFirst = (doc: string, remote: boolean) => {
    const head = parse(doc).head
    const first = head.firstElementChild
    expect(first?.nodeName.toLowerCase()).toBe('meta')
    expect(first?.getAttribute('http-equiv')).toBe('Content-Security-Policy')
    expect(first?.getAttribute('content')).toBe(buildCsp({ remote }))
  }

  it('puts the CSP <meta> first in <head>, before the mail\'s own styles and links', () => {
    const sanitized = sanitizeMail(
      '<head><link rel="stylesheet" href="https://example.com/s.css"><style>p{color:red}</style></head><body><header>h</header><p>x</p></body>',
      { allowRemote: true },
    )
    const doc = buildMailDocument(sanitized.html, { remote: true })
    metaFirst(doc, true)
    expect(doc.indexOf('Content-Security-Policy')).toBeLessThan(doc.indexOf('<link'))
  })

  it('adds a <head> when the input has none', () => {
    metaFirst(buildMailDocument('<p>x</p>', { remote: false }), false)
  })

  it('a <header> before <head> does not take the CSP', () => {
    const doc = buildMailDocument('<header>h</header><html><head></head><body></body></html>', { remote: false })
    expect(doc.indexOf('Content-Security-Policy')).toBeGreaterThan(doc.indexOf('<head>'))
  })

  it('every sanitized document starts with <html><head>', () => {
    for (const html of ['x', '<body background="https://example.com/b.png">x</body>', '<header>h</header><p>x</p>']) {
      const out = sanitizeMail(html).html
      expect(out.startsWith('<html><head>')).toBe(true)
      metaFirst(buildMailDocument(out, { remote: false }), false)
    }
  })
})

// These cases pin which mail counts as setting its own colours.
describe('setsColours', () => {
  const coloured = (html: string) => setsColours(sanitizeMail(html).html)

  it.each([
    ['<p style="color:#c00">Hi</p>'],
    ['<table bgcolor="#eee"><tr><td>Hi</td></tr></table>'],
    ['<style>p{background:#eee}</style><p>Hi</p>'],
  ])('%s is coloured: it keeps its white page', (html) => {
    expect(coloured(html)).toBe(true)
  })

  it('<p>Hi</p><blockquote type="cite">…</blockquote> is uncoloured: theme colours', () => {
    expect(coloured('<p>Hi</p><blockquote type="cite"><p>Earlier</p></blockquote>')).toBe(false)
  })

  it.each([
    ['a background-color style', '<div style="background-color: #fafafa">Hi</div>'],
    ['a <font color>', '<font color="red">Hi</font>'],
    ['a <body bgcolor>', '<body bgcolor="#000000"><p>Hi</p></body>'],
    ['a <style> color rule', '<style>.x { color: #c00 }</style><p class="x">Hi</p>'],
    ['a <style> background-color rule', '<style>body{background-color:#000}</style><p>Hi</p>'],
  ])('%s is coloured', (_name, html) => {
    expect(coloured(html)).toBe(true)
  })

  it.each([
    ['plain paragraphs and links', '<p>Hi <a href="https://example.com/">there</a></p>'],
    ["Eigenpost's quote bar (a border colour only)", '<blockquote type="cite" class="imapio-quote" style="margin:0 0 0 .8ex;border-left:1px solid #ccc;padding-left:1ex"><p>x</p></blockquote>'],
    ['layout styles', '<div style="font-size:14px;margin:0 auto;max-width:600px">Hi</div>'],
    ['a <style> without colours', '<style>p{margin:0;font-family:sans-serif}</style><p>Hi</p>'],
  ])('%s is uncoloured', (_name, html) => {
    expect(coloured(html)).toBe(false)
  })
})

describe('buildMailDocument with a theme', () => {
  const theme = { background: 'oklch(0.145 0 0)', foreground: 'oklch(0.985 0 0)' }

  it("draws uncoloured mail in the theme's background, text and link colours", () => {
    const head = parse(buildMailDocument('<p>Hi</p>', { remote: false, theme })).head
    expect(head.firstElementChild?.getAttribute('http-equiv')).toBe('Content-Security-Policy')
    const themed = head.children[2]
    expect(themed?.nodeName.toLowerCase()).toBe('style')
    const css = themed?.textContent ?? ''
    expect(css).toContain(':root{color-scheme:dark}')
    expect(css).toContain(`:where(body:not([bgcolor])){background-color:${theme.background}}`)
    expect(css).toContain(`:where(body:not([text])){color:${theme.foreground}}`)
    expect(css).toContain(`:where(a){color:${theme.foreground}}`)
  })

  it("can't turn a stylesheet's comment markers into tags", () => {
    for (const sheet of [
      'p{color:black}<-->/style><-->img src=x onerror=alert(1)>',
      'p{color:black}<<!--/style><<!--img src=x onerror=alert(1)>',
      'p{color:black}<<!<!---->/style>',
    ]) {
      const { html } = sanitizeMail(`<style>${sheet}</style><p>Hi</p>`)
      const doc = parse(buildMailDocument(html, { remote: false, theme }))
      expect(doc.querySelector('img')).toBeNull()
      expect(Array.from(doc.querySelectorAll('style')).every((style) => !/<\/style/i.test(style.textContent ?? ''))).toBe(true)
    }
  })

  it('without a theme (light mode, or coloured mail) adds nothing after the base style', () => {
    for (const doc of [buildMailDocument('<p>Hi</p>', { remote: false }), buildMailDocument('<p>Hi</p>', { remote: false, theme: null })]) {
      const head = parse(doc).head
      expect(head.children).toHaveLength(2)
      expect(doc).not.toContain('color-scheme:dark')
    }
  })

  it("keeps the mail's own head after the themed style", () => {
    const sanitized = sanitizeMail('<head><style>p{margin:0}</style></head><body><p>Hi</p></body>').html
    const doc = buildMailDocument(sanitized, { remote: false, theme })
    expect(doc.indexOf('color-scheme:dark')).toBeLessThan(doc.indexOf('p{margin:0}'))
  })
})

describe('frame base style', () => {
  /** The base `<style>` right after the CSP `<meta>`, as its rules (`selector{body}`). */
  function baseRules(): { selector: string; body: string }[] {
    const style = parse(buildMailDocument('<p>x</p>', { remote: false })).head.children[1]
    expect(style?.nodeName.toLowerCase()).toBe('style')
    return [...(style?.textContent ?? '').matchAll(/([^{}]+)\{([^{}]*)\}/g)].map((match) => ({
      selector: match[1],
      body: match[2],
    }))
  }
  const rule = (selector: string) => baseRules().find((candidate) => candidate.selector === selector)?.body

  it('keeps images, video and tables inside the frame', () => {
    expect(rule(':where(img,video)')).toBe('max-width:100%')
    expect(rule('img[width],img[style*="width"],video')).toContain('height:auto!important')
    expect(rule(':where(table)')).toBe('max-width:100%')
  })

  it('wraps long words and scrolls sideways only as the last resort', () => {
    expect(rule(':where(body)')).toContain('overflow-wrap:break-word')
    expect(rule('html')).toBe('overflow:auto!important')
    expect(rule(':where(pre)')).toBe('white-space:pre-wrap')
  })

  it('paints the white sheet on body only: the root has no background colour', () => {
    expect(rule(':where(body:not([bgcolor]))')).toBe('background-color:#fff')
    expect(rule(':where(body:not([text]))')).toBe('color:#000')
    const rootRules = baseRules().filter(({ selector }) => /html|:root/.test(selector))
    expect(rootRules.length).toBeGreaterThan(0)
    for (const { body } of rootRules) expect(body).not.toMatch(/background(-color)?:/)
  })

  it('draws a quiet scrollbar: a neutral thumb on no track', () => {
    const declarations = baseRules()
      .filter(({ selector }) => selector === ':where(html)')
      .map(({ body }) => body)
      .join(';')
    expect(declarations).toMatch(/scrollbar-color:rgb\(128 128 128\/\.5\) transparent/)
    expect(declarations).toContain('scrollbar-width:thin')
  })
})

describe("a mail's own max-width in the frame", () => {
  const FRAME = 'calc(100vw - 16px)'
  const styleOf = (html: string, selector: string) => parse(sanitizeMail(html).html).querySelector(selector)?.getAttribute('style')

  it.each([
    ['img', '<img src="data:image/png;base64,AA" style="max-width:100px">'],
    ['video', '<video style="max-width:100px"></video>'],
    ['table', '<table style="max-width:100px"><tr><td>x</td></tr></table>'],
  ])('%s keeps its limit but never exceeds the frame', (tag, html) => {
    expect(styleOf(html, tag)).toBe(`max-width:min(100px,${FRAME})`)
  })

  it('caps it among other declarations, whatever its spacing or case', () => {
    expect(styleOf('<table style="width:100%;MAX-WIDTH : 600.5px;color:red"><tr><td>x</td></tr></table>', 'table')).toBe(
      `width:100%;max-width:min(600.5px,${FRAME});color:red`,
    )
  })

  it('leaves a max-width that is not in pixels', () => {
    expect(styleOf('<table style="max-width:50%"><tr><td>x</td></tr></table>', 'table')).toBe('max-width:50%')
  })

  it('leaves min-width and width alone', () => {
    expect(styleOf('<table style="min-width:100px;width:200px"><tr><td>x</td></tr></table>', 'table')).toBe(
      'min-width:100px;width:200px',
    )
  })

  it.each([
    ['div', '<div style="max-width:100px">x</div>'],
    ['p', '<p style="max-width:100px">x</p>'],
    ['td', '<table><tr><td style="max-width:100px">x</td></tr></table>'],
  ])("another element's stays as written: %s", (tag, html) => {
    expect(styleOf(html, tag)).toBe('max-width:100px')
  })

  it("quoteForSending keeps the sender's own value", () => {
    expect(quoteForSending('<img src="https://example.com/a.png" style="max-width:100px">')).toBe(
      '<img src="https://example.com/a.png" style="max-width:100px">',
    )
    expect(quoteForSending('<table style="max-width:100px"><tbody><tr><td>x</td></tr></tbody></table>')).toBe(
      '<table style="max-width:100px"><tbody><tr><td>x</td></tr></tbody></table>',
    )
  })
})

// The outgoing quote vectors (docs/api/compose-and-drafts.md#test-vectors-outgoing-quote). `restoreRemote` was not
// built: `quoteForSending` sanitizes again with remote and `cid:` references kept.
describe('quoteForSending (contract vectors)', () => {
  it.each([
    ['<html><head><style>p{color:red}</style></head><body><p>Hi</p></body></html>', '<p>Hi</p>'],
    ['<link rel="stylesheet" href="https://example.com/a.css"><p>Hi</p>', '<p>Hi</p>'],
    ['<p style="color:red">Hi</p>', '<p style="color:red">Hi</p>'],
    ['<img src="https://example.com/a.png">', '<img src="https://example.com/a.png">'],
    ['<img src="cid:logo@example.com">', '<img src="cid:logo@example.com">'],
  ])('%s', (original, written) => {
    expect(quoteForSending(original)).toBe(written)
  })

  it('still removes anything executable', () => {
    const out = quoteForSending('<p onclick="x()">Hi</p><script>alert(1)</script>')
    expect(out).toBe('<p>Hi</p>')
  })
})

describe('mailAppearance', () => {
  const app = { background: 'black', foreground: 'white' }
  const dark = '<html><head><style>@media (prefers-color-scheme: dark){p{color:white!important}}</style></head><body><p style="color:black">x</p></body></html>'
  const designed = '<html><body><p style="color:#c00">x</p></body></html>'
  const plain = '<html><body><p>x</p></body></html>'

  it('lets mail with its own dark styles use them in dark mode', () => {
    expect(mailAppearance(dark, app)).toEqual({ theme: null, ownDark: true, dark: true, adapt: null })
    expect(buildMailDocument(dark, { remote: false, ownDark: true })).toContain('color-scheme:light dark')
  })
  it('recolours designed mail without dark styles in its frame, leaving the document as sent', () => {
    expect(mailAppearance(designed, app)).toEqual({ theme: null, ownDark: false, dark: true, adapt: app })
  })
  it('draws mail with no colours in the theme', () => {
    expect(mailAppearance(plain, app)).toEqual({ theme: app, ownDark: false, dark: true, adapt: null })
  })
  it('stays light in light mode', () => {
    expect(mailAppearance(dark, null)).toEqual({ theme: null, ownDark: false, dark: false, adapt: null })
  })
})
