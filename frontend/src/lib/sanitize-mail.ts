/**
 * Sanitizes a mail's HTML for the reading pane's sandboxed frame. Two layers: this sanitizer moves every remote reference aside and removes what
 * could run, submit or navigate; `buildCsp` then stops anything it missed from loading.
 *
 * Remote references (`http:`, `https:`, `//host`) in resource attributes, inline
 * styles, `<style>` blocks and `<link rel=stylesheet>` are moved into `data-eigenpost-*`
 * attributes and counted, unless `allowRemote` is set ("Load images"). `data:` is kept;
 * `cid:` is replaced by the embedded image's `data:` URL from `cidImages`, or left
 * blank. Any other reference (relative, `javascript:`, unknown schemes) is dropped.
 */
import DOMPurify from 'dompurify'

export interface SanitizeOptions {
  /** Keep remote references in place (the user chose "Load images"). */
  allowRemote?: boolean
  /** Lower-cased Content-ID → `data:` URL for the embedded images that were fetched. */
  cidImages?: ReadonlyMap<string, string>
  /** Keep `cid:` references as they are (a quote being sent with its inline parts). */
  keepCid?: boolean
}

export interface SanitizedMail {
  /** A whole document (`<html><head>…`), without the CSP; see `buildMailDocument`. */
  html: string
  /** Remote references found; moved aside unless `allowRemote`. */
  blockedCount: number
}

/** Prefix of the attributes holding remote references while they are blocked. */
const HELD = 'data-eigenpost-'

/** Marks an embedded image that wasn't fetched: hidden, never a broken-image icon. */
const MISSING = 'data-eigenpost-missing'

/** A transparent 1×1 GIF: a blocked remote image keeps its box but shows nothing. */
const BLANK_IMAGE = 'data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7'

/** Forms and controls, frames and plugins, and document-level redirects. */
const FORBIDDEN_TAGS = [
  'script',
  'noscript',
  'form',
  'input',
  'button',
  'select',
  'option',
  'optgroup',
  'textarea',
  'datalist',
  'output',
  'keygen',
  'iframe',
  'frame',
  'frameset',
  'object',
  'embed',
  'applet',
  'param',
  'portal',
  'base',
  'meta',
]

const FORBIDDEN_ATTRS = ['ping', 'action', 'formaction', 'srcdoc']

/** Attributes that load a resource, on any element. `href` is handled separately. */
const RESOURCE_ATTRS = ['src', 'poster', 'background']

/** The frame's width less the body's 8 px padding on each side. */
const FRAME_WIDTH = 'calc(100vw - 16px)'

const LINK_SCHEMES = /^(?:https?:|mailto:|tel:)/i

const REMOTE = /^(?:https?:)?\/\//i

let active: { allowRemote: boolean; cidImages: ReadonlyMap<string, string>; keepCid: boolean; blocked: number } = {
  allowRemote: false,
  cidImages: new Map(),
  keepCid: false,
  blocked: 0,
}

type Reference = { kind: 'remote' } | { kind: 'data' } | { kind: 'cid'; dataUrl: string | null } | { kind: 'drop' }

/** How a resource URL is treated. */
function classify(rawUrl: string): Reference {
  const url = rawUrl.trim()
  if (REMOTE.test(url)) return { kind: 'remote' }
  if (/^data:/i.test(url) || (active.keepCid && /^cid:/i.test(url))) return { kind: 'data' }
  if (/^cid:/i.test(url)) return { kind: 'cid', dataUrl: active.cidImages.get(normalizeCid(url.slice(4))) ?? null }
  return { kind: 'drop' }
}

/** A `cid:` reference's Content-ID: percent-decoded (RFC 2392), lower-cased. */
export function normalizeCid(id: string): string {
  let decoded = id
  if (/%[0-9a-f]{2}/i.test(id)) {
    try {
      decoded = decodeURIComponent(id)
    } catch (err) {
      if (!(err instanceof URIError)) throw err
    }
  }
  return decoded.trim().replace(/^<|>$/g, '').toLowerCase()
}

/** Every Content-ID the HTML references with `cid:`, in first-use order. */
export function findCidReferences(html: string): string[] {
  const found = new Set<string>()
  for (const match of html.matchAll(/cid:([^\s"'()<>,;\\]+)/gi)) {
    found.add(normalizeCid(match[1]))
  }
  return [...found]
}

/** `@import url(...)` / `@import "..."` (groups 2, 4), or a lone `url(...)` (group 6). */
const CSS_REFERENCE =
  /@import\s+(?:url\(\s*(['"]?)([^'")]*)\1\s*\)|(['"])([^'"]*)\3)[^;]*;?|url\(\s*(['"]?)([^'")]*)\5\s*\)/gi

/** Rewrites `url(...)` and `@import` in CSS; returns the CSS and the remote count. */
function rewriteCss(css: string): { css: string; remote: number } {
  let remote = 0
  // One pass, so a kept `@import url(...)` isn't seen again as a lone `url(...)`.
  const out = css.replace(
    CSS_REFERENCE,
    (
      whole: string,
      _q1: string | undefined,
      importUrl: string | undefined,
      _q2: string | undefined,
      importString: string | undefined,
      _q3: string | undefined,
      url: string | undefined,
    ) => {
      if (url === undefined) {
        const target = classify(importUrl ?? importString ?? '')
        if (target.kind !== 'remote') return ''
        remote += 1
        return active.allowRemote ? whole : ''
      }
      const target = classify(url)
      switch (target.kind) {
        case 'data':
          return whole
        case 'cid':
          return target.dataUrl === null ? 'none' : `url("${target.dataUrl}")`
        case 'remote':
          remote += 1
          return active.allowRemote ? whole : 'none'
        case 'drop':
          return 'none'
      }
    },
  )
  return { css: out, remote }
}

/**
 * Splits a `srcset` into its candidates the way the HTML parser does: a URL runs to the
 * next whitespace (so a `data:` URL keeps its commas), then descriptors up to a comma.
 */
function parseSrcset(value: string): { url: string; descriptor: string }[] {
  const candidates: { url: string; descriptor: string }[] = []
  let pos = 0
  while (pos < value.length) {
    while (pos < value.length && /[\s,]/.test(value[pos])) pos += 1
    if (pos >= value.length) break
    const start = pos
    while (pos < value.length && !/\s/.test(value[pos])) pos += 1
    let url = value.slice(start, pos)
    let descriptor = ''
    if (url.endsWith(',')) {
      url = url.replace(/,+$/, '')
    } else {
      const descStart = pos
      let depth = 0
      while (pos < value.length && (value[pos] !== ',' || depth > 0)) {
        if (value[pos] === '(') depth += 1
        else if (value[pos] === ')' && depth > 0) depth -= 1
        pos += 1
      }
      descriptor = value.slice(descStart, pos).trim()
    }
    candidates.push({ url, descriptor })
  }
  return candidates
}

/** `srcset` candidates rewritten; null drops the attribute. */
function rewriteSrcset(value: string): { value: string | null; remote: boolean } {
  let remote = false
  const kept: string[] = []
  const candidate = (url: string, descriptor: string) => (descriptor === '' ? url : `${url} ${descriptor}`)
  for (const { url, descriptor } of parseSrcset(value)) {
    const target = classify(url)
    if (target.kind === 'remote') {
      remote = true
      kept.push(candidate(url, descriptor))
    } else if (target.kind === 'data') {
      kept.push(candidate(url, descriptor))
    } else if (target.kind === 'cid' && target.dataUrl !== null) {
      kept.push(candidate(target.dataUrl, descriptor))
    }
  }
  return { value: kept.length > 0 ? kept.join(', ') : null, remote }
}

/** Moves `name` aside into `data-eigenpost-<name>` (or keeps it when remote is allowed). */
function holdRemote(node: Element, name: string, value: string) {
  active.blocked += 1
  if (active.allowRemote) return
  node.setAttribute(`${HELD}${name.replace(':', '-')}`, value)
  node.removeAttribute(name)
}

function rewriteResource(node: Element, name: string) {
  const value = node.getAttribute(name)
  if (value === null) return
  const target = classify(value)
  switch (target.kind) {
    case 'remote':
      holdRemote(node, name, value)
      return
    case 'data':
      return
    case 'cid':
      if (target.dataUrl === null) {
        node.removeAttribute(name)
        node.setAttribute(MISSING, '')
      } else {
        node.setAttribute(name, target.dataUrl)
      }
      return
    case 'drop':
      node.removeAttribute(name)
  }
}

const FORBIDDEN = new Set(FORBIDDEN_TAGS)

function hardenElement(node: Element) {
  const tag = node.nodeName.toLowerCase()
  // Some forbidden elements reach this hook before DOMPurify drops them; they load
  // nothing and are not counted.
  if (FORBIDDEN.has(tag)) {
    node.remove()
    return
  }

  if (tag === 'link') {
    const href = node.getAttribute('href') ?? ''
    const isStylesheet = (node.getAttribute('rel') ?? '').trim().toLowerCase() === 'stylesheet'
    if (!isStylesheet || classify(href).kind !== 'remote') {
      node.remove()
      return
    }
    holdRemote(node, 'href', href)
    return
  }

  if (tag === 'a' || tag === 'area') {
    for (const name of ['href', 'xlink:href']) {
      const href = node.getAttribute(name)
      if (href !== null && !LINK_SCHEMES.test(href.trim())) node.removeAttribute(name)
    }
    node.setAttribute('target', '_blank')
    node.setAttribute('rel', 'noopener noreferrer')
  } else {
    // `<svg><image href>`, `<use href>` and the like load what they point at.
    for (const name of ['href', 'xlink:href']) {
      if (node.hasAttribute(name)) rewriteResource(node, name)
    }
  }

  for (const name of RESOURCE_ATTRS) rewriteResource(node, name)

  const srcset = node.getAttribute('srcset')
  if (srcset !== null) {
    const rewritten = rewriteSrcset(srcset)
    if (rewritten.remote) {
      holdRemote(node, 'srcset', srcset)
      if (active.allowRemote && rewritten.value !== null) node.setAttribute('srcset', rewritten.value)
    } else if (rewritten.value === null) {
      node.removeAttribute('srcset')
    } else {
      node.setAttribute('srcset', rewritten.value)
    }
  }

  const style = node.getAttribute('style')
  if (style !== null) {
    const rewritten = rewriteCss(style)
    active.blocked += rewritten.remote
    if (rewritten.remote > 0 && !active.allowRemote) node.setAttribute(`${HELD}style`, style)
    // Not in a quote being sent: other mail apps get the sender's own value.
    const sized = !active.keepCid && (tag === 'img' || tag === 'video' || tag === 'table')
    node.setAttribute('style', sized ? capInlineMaxWidth(rewritten.css) : rewritten.css)
  }

  if (!active.keepCid) loosenFixedWidth(node, tag)
  if (tag === 'img') blankBlockedImage(node)
}

/** Wider than this, a fixed width can't fit a phone, so it is treated as a limit. */
const WIDE_PX = 320
const WIDE_WIDTH = /(^|[;\s])width\s*:\s*([\d.]+)px\s*(!important)?\s*(?=;|$)/i
const WIDE_MIN_WIDTH = /(^|[;\s])min-width\s*:\s*([\d.]+)px\s*(!important)?\s*(;|$)/gi
const LAYOUT_TAGS = new Set(['table', 'div', 'center', 'section', 'article', 'header', 'footer', 'main', 'p'])

/** Mail laid out at a fixed width (a 600 or 742 px table) reflows to a narrower frame, as
 * Gmail's app does: on a box the width becomes its limit, on a cell it is dropped, and a wide
 * `min-width` goes. No `max-width` alone can do it: a table keeps the width it is given.
 * Narrower widths stay, so a 50 px gutter or a 140 px logo keeps its size. */
function loosenFixedWidth(node: Element, tag: string) {
  const cell = tag === 'td' || tag === 'th'
  if (!cell && !LAYOUT_TAGS.has(tag)) return
  let css = node.getAttribute('style') ?? ''
  css = css.replace(WIDE_MIN_WIDTH, (match, lead: string, px: string, _important, end: string) =>
    Number(px) >= WIDE_PX ? lead + end : match,
  )
  const inline = WIDE_WIDTH.exec(css)
  let wide = inline !== null && Number(inline[2]) >= WIDE_PX ? Number(inline[2]) : null
  if (wide !== null && inline !== null) css = css.replace(WIDE_WIDTH, inline[1] ?? '')
  const attribute = node.getAttribute('width')
  if (attribute !== null && /^\s*\d+(\.\d+)?\s*(px)?\s*$/i.test(attribute) && Number.parseFloat(attribute) >= WIDE_PX) {
    node.removeAttribute('width')
    // An inline width under the threshold is the one the browser would use; it stays.
    if (inline === null) wide = Number.parseFloat(attribute)
  }
  if (wide !== null && !cell) {
    const limit = /(^|[;\s])max-width\s*:/i.test(css) ? '' : `;max-width:${wide}px`
    css = `${css.replace(/;\s*$/, '')};width:100%${limit}`.replace(/^;/, '')
  }
  if (css !== (node.getAttribute('style') ?? '')) {
    if (css.trim() === '') node.removeAttribute('style')
    else node.setAttribute('style', css)
  }
}

/** A `max-width` in pixels stays the mail's limit but never exceeds the frame. */
function capInlineMaxWidth(css: string): string {
  return css.replace(/(^|[;\s])max-width\s*:\s*([\d.]+px)/gi, `$1max-width:min($2,${FRAME_WIDTH})`)
}

/** A blocked remote image becomes an empty box of its own size: no broken-image icon
 * and no alt text. Its `src`, `srcset` and `alt` stay in `data-eigenpost-*`. */
function blankBlockedImage(node: Element) {
  if (active.allowRemote) return
  if (!node.hasAttribute(`${HELD}src`) && !node.hasAttribute(`${HELD}srcset`)) return
  if (!node.hasAttribute('src') && !node.hasAttribute('srcset')) node.setAttribute('src', BLANK_IMAGE)
  const alt = node.getAttribute('alt')
  if (alt !== null) {
    node.setAttribute(`${HELD}alt`, alt)
    node.removeAttribute('alt')
  }
}

const purify = DOMPurify(window)

purify.addHook('uponSanitizeAttribute', (_node, data) => {
  // The sender's own `data-eigenpost-*` attributes are never trusted as ours.
  if (data.attrName.startsWith(HELD)) data.keepAttr = false
})

purify.addHook('afterSanitizeElements', (node) => {
  if (node.nodeName.toLowerCase() !== 'style') return
  const rewritten = rewriteCss(node.textContent ?? '')
  active.blocked += rewritten.remote
  if (rewritten.css !== node.textContent) node.textContent = rewritten.css
})

purify.addHook('afterSanitizeAttributes', hardenElement)

/** Sanitizes a mail's HTML (see the module comment). */
export function sanitizeMail(html: string, options: SanitizeOptions = {}): SanitizedMail {
  active = {
    allowRemote: options.allowRemote ?? false,
    cidImages: options.cidImages ?? new Map(),
    keepCid: options.keepCid ?? false,
    blocked: 0,
  }
  // WHOLE_DOCUMENT keeps <style> blocks, which fragment mode drops; the frame is a
  // document of its own anyway.
  const out = purify.sanitize(html, {
    WHOLE_DOCUMENT: true,
    ADD_TAGS: ['link'],
    FORBID_TAGS: FORBIDDEN_TAGS,
    FORBID_ATTR: FORBIDDEN_ATTRS,
  })
  return { html: out, blockedCount: active.blocked }
}

/** The frame's Content-Security-Policy: nothing remote unless `remote`. */
export function buildCsp({ remote }: { remote: boolean }): string {
  const extra = remote ? ' https: http:' : ''
  return `default-src 'none'; img-src data:${extra}; style-src 'unsafe-inline'${extra}; font-src data:${extra}`
}

/** Before the mail's own styles. Light scheme, matching the frame element's, so the frame's
 * canvas stays transparent; no root background, and a transparent root image stops the body's
 * background from spreading to the canvas, so the white sheet ends where the mail ends. Sheet,
 * text and spacing are `:where()` (no specificity) and skip `bgcolor`/`text` hints, so the
 * mail's own colours win. Images, video and tables stay inside the frame unless the mail's
 * stylesheet says otherwise, long words wrap, and whatever is still wider scrolls sideways.
 * Unfetched embedded images stay hidden. */
const BASE_STYLE =
  '<style>' +
  ':root{color-scheme:light}' +
  ':where(html){background-image:linear-gradient(transparent,transparent)}' +
  'html{overflow:auto!important}' +
  // A neutral thumb on no track: the light scheme would paint a bright scrollbar on the
  // dark pane, and the frame can't read the app's tokens.
  ':where(html){scrollbar-color:rgb(128 128 128/.5) transparent;scrollbar-width:thin}' +
  'body{overflow:visible!important}' +
  // `break-word`, not `anywhere`: `anywhere` lowers a word's minimum width to one letter, so
  // the columns of an auto-width table collapse around their text.
  ':where(body){margin:0;padding:8px;overflow-wrap:break-word}' +
  // Mail that sets no font reads in a sans-serif, as in other mail apps, not the
  // browser's Times; the mail's own fonts still win (zero specificity).
  ':where(body){font-family:Arial,Helvetica,sans-serif}' +
  // A quote from Eigenpost, Apple Mail and others (`type=cite`) gets the usual bar.
  ':where(blockquote[type=cite]){margin:0 0 0 .8ex;border-left:1px solid #ccc;padding-left:1ex}' +
  ':where(body:not([bgcolor])){background-color:#fff}' +
  ':where(body:not([text])){color:#000}' +
  // Size limits are `:where()` too: a `max-width` the mail sets wins (`capInlineMaxWidth` keeps
  // inline ones inside the frame), so a 100 px logo with `width:100%` stays 100 px.
  ':where(img,video){max-width:100%}' +
  // A percentage lets an auto-width cell shrink its image to nothing; the frame's width doesn't.
  `:where(td img,td video,th img,th video){max-width:${FRAME_WIDTH}}` +
  'img[width],img[style*="width"],video{height:auto!important}' +
  ':where(table){max-width:100%}' +
  ':where(div,center,p,blockquote,section,article,header,footer,main,aside,figure,h1,h2,h3,h4,h5,h6,ul,ol,dl){max-width:100%}' +
  ':where(pre){white-space:pre-wrap}' +
  `img[${MISSING}]{visibility:hidden}` +
  '</style>'

const COLOUR_PROPERTIES = new Set(['color', 'background', 'background-color', 'background-image'])
const COLOUR_ATTRIBUTES = '[bgcolor],[background],[text],[color],[link],[vlink],[alink]'
const TEXT_KEYWORDS = new Set(['windowtext', 'auto', 'inherit', 'currentcolor', 'initial', 'unset', 'black'])
const BACKGROUND_KEYWORDS = new Set(['transparent', 'none', 'inherit', 'initial', 'unset', 'white', 'window'])
/** How far apart red, green and blue can be for a colour to still read as grey. */
const GREY_TOLERANCE = 16
/** Word and Outlook put these in the stylesheet of every message, typed or not. */
const LINK_SELECTOR = /^(?:a(?::[a-z-]+)?|(?:span)?\.MsoHyperlink(?:Followed)?)$/i

function parseChannels(value: string): { rgb: [number, number, number]; alpha: number } | null {
  const hex = /^#([0-9a-f]{3}|[0-9a-f]{6})$/i.exec(value)
  if (hex) {
    const digits = hex[1].length === 3 ? hex[1].replace(/./g, '$&$&') : hex[1]
    const channel = (at: number) => parseInt(digits.slice(at, at + 2), 16)
    return { rgb: [channel(0), channel(2), channel(4)], alpha: 1 }
  }
  const fn = /^rgba?\(([^)]*)\)$/i.exec(value)
  if (!fn) return null
  const parts = fn[1].split(/[\s,/]+/).filter(Boolean).map(Number)
  if (parts.length < 3 || parts.some(Number.isNaN)) return null
  return { rgb: [parts[0], parts[1], parts[2]], alpha: parts[3] ?? 1 }
}

function cleanValue(value: string): string {
  return value.replace(/!important/i, '').trim().toLowerCase()
}

/** Text a mail app added by default: black, or any grey, which a theme can replace. */
function isNeutralText(raw: string): boolean {
  const value = cleanValue(raw)
  if (TEXT_KEYWORDS.has(value)) return true
  const parsed = parseChannels(value)
  if (parsed === null) return false
  return Math.max(...parsed.rgb) - Math.min(...parsed.rgb) <= GREY_TOLERANCE
}

/** Only pure white or nothing: a tinted panel is the sender's design. */
function isNeutralBackground(raw: string): boolean {
  const value = cleanValue(raw)
  if (BACKGROUND_KEYWORDS.has(value)) return true
  const parsed = parseChannels(value)
  if (parsed === null) return false
  return parsed.alpha === 0 || parsed.rgb.every((channel) => channel === 255)
}

function isNeutralDeclaration(property: string, value: string, onLink: boolean): boolean {
  if (property !== 'color') return isNeutralBackground(value)
  return onLink || isNeutralText(value)
}

function splitDeclaration(declaration: string): { property: string; value: string } | null {
  const colon = declaration.indexOf(':')
  if (colon === -1) return null
  return { property: declaration.slice(0, colon).trim().toLowerCase(), value: declaration.slice(colon + 1) }
}

/** Declarations with the colour ones left out; `null` when one of them is a real colour. */
function withoutNeutralColours(css: string, onLink: boolean): string | null {
  const kept: string[] = []
  for (const declaration of css.split(';')) {
    const parsed = splitDeclaration(declaration)
    if (parsed === null || !COLOUR_PROPERTIES.has(parsed.property)) {
      kept.push(declaration)
    } else if (!isNeutralDeclaration(parsed.property, parsed.value, onLink)) {
      return null
    }
  }
  return kept.join(';')
}

function isLinkRule(selectors: string): boolean {
  return selectors.split(',').every((selector) => LINK_SELECTOR.test(selector.trim()))
}

/** A stylesheet with the neutral colours out; `null` when it sets a real colour. */
function stylesheetWithoutNeutralColours(sheet: string): string | null {
  // Comments and the `<!--` `-->` markers become a space, as CSS reads them: taken out
  // outright they could join the text around them into a tag, `<-->/style>` into `</style>`.
  const css = sheet.replace(/\/\*[\s\S]*?\*\//g, ' ').split('<!--').join(' ').split('-->').join(' ')
  let real = false
  const result = css.replace(/([^{}]+)\{([^{}]*)\}/g, (rule, selectors: string, declarations: string) => {
    const stripped = withoutNeutralColours(declarations, isLinkRule(selectors))
    if (stripped === null) {
      real = true
      return rule
    }
    return `${selectors}{${stripped}}`
  })
  // The sheet goes back into the page as it is, so it keeps the sanitizer's own rule for
  // a stylesheet's text: no `<` before `/`, `!` or a letter. A sheet that would break it
  // stays as the sender wrote it.
  if (real || /<[/\w!]/.test(result)) return null
  return result
}

function hasNeutralColourAttribute(element: Element, name: string): boolean {
  const value = element.getAttribute(name)
  if (value === null) return true
  if (name === 'link' || name === 'vlink' || name === 'alink') return true
  if (name === 'text' || name === 'color') return isNeutralText(value)
  if (name === 'bgcolor') return isNeutralBackground(value)
  return false
}

const COLOUR_ATTRIBUTE_NAMES = ['bgcolor', 'background', 'text', 'color', 'link', 'vlink', 'alink']

/**
 * The mail with every default colour taken out, or `null` if any colour in it is the
 * sender's own. Mail apps write black text and white pages into plain typed messages, so
 * those don't count; one real colour anywhere leaves the whole mail as designed.
 */
function plainMailDocument(sanitizedHtml: string): Document | null {
  const doc = new DOMParser().parseFromString(sanitizedHtml, 'text/html')
  for (const style of Array.from(doc.querySelectorAll('style'))) {
    const stripped = stylesheetWithoutNeutralColours(style.textContent ?? '')
    if (stripped === null) return null
    style.textContent = stripped
  }
  for (const element of Array.from(doc.querySelectorAll('[style]'))) {
    const stripped = withoutNeutralColours(element.getAttribute('style') ?? '', element.closest('a') !== null)
    if (stripped === null) return null
    element.setAttribute('style', stripped)
  }
  for (const element of Array.from(doc.querySelectorAll(COLOUR_ATTRIBUTES))) {
    for (const name of COLOUR_ATTRIBUTE_NAMES) {
      if (!hasNeutralColourAttribute(element, name)) return null
      element.removeAttribute(name)
    }
  }
  return doc
}

/**
 * Whether sanitized mail sets a colour of its own. Mail that doesn't takes the app's theme
 * as it is drawn; mail that does is recoloured colour by colour once it is in its frame.
 */
export function setsColours(sanitizedHtml: string): boolean {
  return plainMailDocument(sanitizedHtml) === null
}

/** Inline black would stay black on the dark page, so a themed mail loses its defaults. */
function withoutDefaultColours(sanitizedHtml: string): string {
  const doc = plainMailDocument(sanitizedHtml)
  if (doc === null) return sanitizedHtml
  const doctype = /^\s*<!doctype[^>]*>/i.exec(sanitizedHtml)?.[0] ?? ''
  return doctype + doc.documentElement.outerHTML
}

/** The rule by which mail brings its own dark design. */
const DARK_QUERY = /@media[^{]*\(\s*prefers-color-scheme\s*:\s*dark\s*\)/i

/** Whether sanitized mail has its own dark styles, the standard media query. */
export function hasDarkStyles(sanitizedHtml: string): boolean {
  const doc = new DOMParser().parseFromString(sanitizedHtml, 'text/html')
  return Array.from(doc.querySelectorAll('style')).some((style) => DARK_QUERY.test(style.textContent ?? ''))
}

/** The app's colours for mail that sets none, in dark mode. */
export interface MailTheme {
  background: string
  foreground: string
}

/** How a mail is drawn under the app's theme (null `appTheme` is light mode). */
export interface MailAppearance {
  /** The app's colours to draw it in, for mail with no colours of its own. */
  theme: MailTheme | null
  /** It has its own dark styles, and the app is dark: let them apply. */
  ownDark: boolean
  /** The frame is dark, which is what `prefers-color-scheme` inside it reports. */
  dark: boolean
  /** Mail with colours of its own, in dark mode: the frame recolours it once loaded
   * (`lib/mail-colours.ts`), keeping the document itself as sent for printing. */
  adapt: MailTheme | null
}

export function mailAppearance(sanitizedHtml: string, appTheme: MailTheme | null): MailAppearance {
  if (appTheme === null) return { theme: null, ownDark: false, dark: false, adapt: null }
  if (hasDarkStyles(sanitizedHtml)) return { theme: null, ownDark: true, dark: true, adapt: null }
  if (setsColours(sanitizedHtml)) return { theme: null, ownDark: false, dark: true, adapt: appTheme }
  return { theme: appTheme, ownDark: false, dark: true, adapt: null }
}

/** The frame's `srcdoc`: the CSP `<meta>` first in `<head>`, then the base style, and
 * with `theme` the theme's colours in place of the white page. With `ownDark` the page
 * itself may go dark, under the mail's own dark styles. */
export function buildMailDocument(
  sanitizedHtml: string,
  { remote, theme = null, ownDark = false }: { remote: boolean; theme?: MailTheme | null; ownDark?: boolean },
): string {
  const themed =
    theme === null
      ? ''
      : '<style>' +
        ':root{color-scheme:dark}' +
        `:where(body:not([bgcolor])){background-color:${theme.background}}` +
        `:where(body:not([text])){color:${theme.foreground}}` +
        `:where(a){color:${theme.foreground}}` +
        ':where(blockquote[type=cite]){border-left-color:rgb(128 128 128/.6)}' +
        // A dark logo on a transparent background would vanish against the theme.
        ':where(img[src]){background-color:#fff}' +
        '</style>'
  const scheme = ownDark ? '<style>:root{color-scheme:light dark}</style>' : ''
  const head = `<meta http-equiv="Content-Security-Policy" content="${buildCsp({ remote })}">${BASE_STYLE}${themed}${scheme}`
  const html = theme === null ? sanitizedHtml : withoutDefaultColours(sanitizedHtml)
  const match = /<head(?:\s[^>]*)?>/i.exec(html)
  if (match === null) return `<head>${head}</head>${html}`
  const at = match.index + match[0].length
  return html.slice(0, at) + head + html.slice(at)
}

/**
 * A quoted original as it goes into a sent reply or forward (the outgoing quote vectors in
 * docs/api/compose-and-drafts.md#test-vectors-outgoing-quote pin it): sanitized like any mail, but with remote
 * and `cid:` references kept, so the recipient sees what the sender sent, and only the
 * body's content: `<head>`, `<style>` and `<link>` are dropped so the original's CSS
 * can't restyle the reply around it. Inline `style` attributes stay.
 */
export function quoteForSending(html: string): string {
  const { html: sanitized } = sanitizeMail(html, { allowRemote: true, keepCid: true })
  const doc = new DOMParser().parseFromString(sanitized, 'text/html')
  doc.body.querySelectorAll('style, link').forEach((node) => node.remove())
  doc.body.querySelectorAll(`[${MISSING}]`).forEach((node) => node.removeAttribute(MISSING))
  return doc.body.innerHTML.trim()
}
