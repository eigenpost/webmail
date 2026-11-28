/** Dark mode for designed mail: each colour mapped on its own, every text colour readable. */
import { afterEach, describe, expect, it } from 'vitest'
import { ADAPTED, adaptMailColours, parseColour } from '@/lib/mail-colours'

/** The app's dark background and foreground, as the theme writes them. */
const theme = { background: 'oklch(0.145 0 0)', foreground: 'oklch(0.985 0 0)' }
const page = parseColour(theme.background)!

type Rgb = { r: number; g: number; b: number; a: number }

function channel(value: number): number {
  const c = value / 255
  return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4
}

function luminance({ r, g, b }: Rgb): number {
  return 0.2126 * channel(r) + 0.7152 * channel(g) + 0.0722 * channel(b)
}

function contrast(one: Rgb, two: Rgb): number {
  const [light, dark] = [luminance(one), luminance(two)].sort((a, b) => b - a)
  return (light + 0.05) / (dark + 0.05)
}

// Backgrounds here are written as `background-color`: jsdom lets an inline `background` shorthand win
// over the `!important` colour set after it, which browsers don't (the shorthand is checked by eye).
const frames: HTMLIFrameElement[] = []

/** A mail in a frame of its own, as the app shows it, recoloured unless `adapt` is false. */
function mail(body: string, head = '', adapt = true): Document {
  const frame = document.createElement('iframe')
  document.body.appendChild(frame)
  frames.push(frame)
  const doc = frame.contentDocument!
  doc.open()
  doc.write(`<!DOCTYPE html><html><head>${head}</head><body>${body}</body></html>`)
  doc.close()
  if (adapt) adaptMailColours(doc, theme)
  return doc
}

function computed(doc: Document, id: string): { text: Rgb; background: Rgb; border: Rgb } {
  const style = doc.defaultView!.getComputedStyle(doc.getElementById(id)!)
  return {
    text: parseColour(style.color)!,
    background: parseColour(style.backgroundColor)!,
    border: parseColour(style.borderTopColor)!,
  }
}

/** The background a reader sees behind an element: its own or the nearest one drawn behind it. */
function drawnBehind(doc: Document, id: string): Rgb {
  let element: Element | null = doc.getElementById(id)
  while (element !== null) {
    const background = parseColour(doc.defaultView!.getComputedStyle(element).backgroundColor)
    if (background !== null && background.a >= 0.5) return background
    element = element.parentElement
  }
  return parseColour(doc.defaultView!.getComputedStyle(doc.documentElement).backgroundColor)!
}

const readable = (doc: Document, id: string) => contrast(computed(doc, id).text, drawnBehind(doc, id))

afterEach(() => {
  for (const frame of frames.splice(0)) frame.remove()
})

describe('parseColour', () => {
  it('reads what browsers compute and what the theme writes', () => {
    expect(parseColour('rgb(204, 0, 0)')).toEqual({ r: 204, g: 0, b: 0, a: 1 })
    expect(parseColour('rgba(0, 0, 0, 0)')).toEqual({ r: 0, g: 0, b: 0, a: 0 })
    expect(parseColour('rgb(10 20 30 / 50%)')).toEqual({ r: 10, g: 20, b: 30, a: 0.5 })
    expect(parseColour('#fff')).toEqual({ r: 255, g: 255, b: 255, a: 1 })
    expect(parseColour('oklch(1 0 0)')).toEqual({ r: 255, g: 255, b: 255, a: 1 })
    expect(parseColour('oklch(0 0 0)')).toEqual({ r: 0, g: 0, b: 0, a: 1 })
  })
  it('gives nothing for what it cannot read', () => {
    expect(parseColour('currentcolor')).toBeNull()
    expect(parseColour('rgb(1, 2)')).toBeNull()
  })
})

// These cases pin how a mail's own colours change in dark mode.
describe('adaptMailColours', () => {
  it('turns a white page dark and its black text light', () => {
    const doc = mail('<div id="sheet" style="background-color:#ffffff"><p id="text" style="color:#000000">Hi</p></div>')
    expect(computed(doc, 'sheet').background).toEqual(page)
    expect(luminance(computed(doc, 'text').text)).toBeGreaterThan(0.6)
    expect(readable(doc, 'text')).toBeGreaterThanOrEqual(4.5)
  })

  it('lightens red text on the dark page, keeping it red', () => {
    const doc = mail('<p id="text" style="color:#c00">Hi</p>')
    const { r, g, b } = computed(doc, 'text').text
    expect(r).toBeGreaterThan(g + 60)
    expect(r).toBeGreaterThan(b + 60)
    expect(readable(doc, 'text')).toBeGreaterThanOrEqual(4.5)
  })

  it('draws a pale tint as a dark panel of its hue a step above the page, with its text light', () => {
    const doc = mail('<div id="notice" style="background-color:#fff3cd;color:#856404">Trial ends</div>')
    const { text, background } = computed(doc, 'notice')
    expect(luminance(background)).toBeGreaterThan(luminance(page))
    expect(luminance(background)).toBeLessThan(0.1)
    // Amber: more red and green than blue, in the panel and in the text.
    expect(background.r).toBeGreaterThan(background.b)
    expect(text.r).toBeGreaterThan(text.b)
    expect(readable(doc, 'notice')).toBeGreaterThanOrEqual(4.5)
  })

  it('keeps a blue button blue with its white text', () => {
    const doc = mail('<a id="button" style="background-color:#0071e3;color:#fff">Read</a>')
    const { text, background } = computed(doc, 'button')
    expect(background.b).toBeGreaterThan(background.r + 80)
    expect(text).toEqual({ r: 255, g: 255, b: 255, a: 1 })
    expect(readable(doc, 'button')).toBeGreaterThanOrEqual(4.5)
  })

  it('darkens a yellow highlight to a shade its text reads on', () => {
    const doc = mail('<p>Bring <span id="mark" style="background-color:yellow">the badge</span></p>')
    const { background } = computed(doc, 'mark')
    expect(background.r).toBeGreaterThan(background.b + 40)
    expect(luminance(background)).toBeLessThan(luminance({ r: 255, g: 255, b: 0, a: 1 }))
    expect(readable(doc, 'mark')).toBeGreaterThanOrEqual(4.5)
  })

  it('leaves a dark band and its white text as sent', () => {
    const doc = mail('<div id="band" style="background-color:#111111;color:#ffffff">Weekly</div>')
    expect(computed(doc, 'band')).toMatchObject({
      background: { r: 17, g: 17, b: 17, a: 1 },
      text: { r: 255, g: 255, b: 255, a: 1 },
    })
  })
})

describe('adaptMailColours', () => {
  it('covers colours from a stylesheet and from attributes, not only inline styles', () => {
    const doc = mail(
      '<p id="styled" class="note">Styled</p><table bgcolor="#eeeeee"><tr><td id="cell">Cell</td></tr></table>' +
        '<font id="font" color="#333333">Font</font>',
      '<style>.note{color:#555;background-color:#f5f5f5}</style>',
    )
    for (const id of ['styled', 'cell', 'font']) expect(readable(doc, id)).toBeGreaterThanOrEqual(4.5)
    expect(luminance(computed(doc, 'styled').background)).toBeLessThan(0.1)
  })

  it('keeps light panels in the order they had: the darker grey stays a step lighter on the dark page', () => {
    const doc = mail('<div id="light" style="background-color:#f5f5f5">a</div><div id="grey" style="background-color:#cccccc">b</div>')
    expect(luminance(computed(doc, 'grey').background)).toBeGreaterThan(luminance(computed(doc, 'light').background))
  })

  it('darkens light borders with their boxes, so a card keeps its outline', () => {
    const doc = mail('<div id="card" style="border:1px solid #dddddd">Card</div>')
    const { border } = computed(doc, 'card')
    expect(luminance(border)).toBeLessThan(0.1)
    expect(luminance(border)).toBeGreaterThan(luminance(page))
  })

  it('leaves text over a background image or a coloured gradient as sent', () => {
    const doc = mail(
      '<div style="background-image:url(data:image/gif;base64,R0lGODlhAQABAAAAACw=)"><p id="over" style="color:#ffffff">Over</p></div>' +
        '<div style="background-image:linear-gradient(#2a4d69,#14283a)"><p id="gradient" style="color:#ffffff">Over</p></div>',
    )
    expect(computed(doc, 'over').text).toEqual({ r: 255, g: 255, b: 255, a: 1 })
    expect(doc.getElementById('over')!.getAttribute('style')).toBe('color:#ffffff')
    expect(doc.getElementById('gradient')!.getAttribute('style')).toBe('color:#ffffff')
  })

  it("draws a bare page in the theme's background and lets the frame's own parts go dark", () => {
    const doc = mail('<p>Hi</p>')
    const root = doc.documentElement
    expect(parseColour(doc.defaultView!.getComputedStyle(root).backgroundColor)).toEqual(page)
    expect(root.style.getPropertyValue('color-scheme')).toBe('dark')
    expect(root.hasAttribute(ADAPTED)).toBe(true)
  })

  it('recolours once: a second pass leaves the colours as the first set them', () => {
    const doc = mail('<p id="text" style="color:#333;background-color:#fafafa">Hi</p>')
    const first = computed(doc, 'text')
    adaptMailColours(doc, theme)
    expect(computed(doc, 'text')).toEqual(first)
  })

  it('turns text a child inherits light as well', () => {
    const doc = mail('<div style="color:#000"><span id="child">Inherited</span></div>')
    expect(luminance(computed(doc, 'child').text)).toBeGreaterThan(0.6)
  })

  it('leaves images alone', () => {
    const doc = mail('<img id="logo" style="background-color:#ffffff" alt="">')
    expect(doc.getElementById('logo')!.getAttribute('style')).toBe('background-color:#ffffff')
  })

  it('does nothing to a mail it was not asked to recolour', () => {
    const doc = mail('<p id="text" style="color:#000">Hi</p>', '', false)
    expect(computed(doc, 'text').text).toEqual({ r: 0, g: 0, b: 0, a: 1 })
    expect(doc.documentElement.hasAttribute(ADAPTED)).toBe(false)
  })

  it('leaves every text colour readable, across hues and lightnesses of text and background', () => {
    const backgrounds = ['#ffffff', '#f5f5f5', '#cccccc', '#888888', '#333333', '#ffff00', '#fff3cd', '#d4edda',
      '#f8d7da', '#0071e3', '#4472c4', '#ff9900', '#00b050', '#7030a0']
    const texts = ['#000000', '#333333', '#777777', '#aaaaaa', '#ffffff', '#c00000', '#0563c1', '#1f3864',
      '#856404', '#00b050', '#ffff00', '#7030a0']
    const cells = backgrounds.flatMap((background, row) =>
      texts.map((text, column) => `<span id="c${row}-${column}" style="background-color:${background};color:${text}">x</span>`),
    )
    const doc = mail(cells.join(''))
    const failing = backgrounds.flatMap((background, row) =>
      texts.flatMap((text, column) => {
        const ratio = readable(doc, `c${row}-${column}`)
        return ratio >= 4.5 ? [] : [`${text} on ${background}: ${ratio.toFixed(2)}`]
      }),
    )
    expect(failing).toEqual([])
  })
})
