import { describe, expect, it } from 'vitest'
import { snippetBeforeQuote, splitHtmlQuote, splitPlainQuote, type QuoteSplit } from '@/lib/quoted-history'

const parse = (html: string) => new DOMParser().parseFromString(html, 'text/html')
/** The text of `html`, each text node trimmed and joined by one space. */
function words(html: string): string {
  const walker = document.createTreeWalker(parse(html).body, NodeFilter.SHOW_TEXT)
  const parts: string[] = []
  for (let node = walker.nextNode(); node !== null; node = walker.nextNode()) {
    const text = (node.textContent ?? '').replace(/\s+/g, ' ').trim()
    if (text !== '') parts.push(text)
  }
  return parts.join(' ')
}

function split(html: string): QuoteSplit {
  const result = splitHtmlQuote(html)
  if (result === null) throw new Error('no quote found')
  return result
}

describe('splitHtmlQuote', () => {
  it("splits Gmail's div.gmail_quote, its attribution inside it", () => {
    const result = split(
      '<div dir="ltr">Thanks, see you then</div><br>' +
        '<div class="gmail_quote"><div class="gmail_attr">On Mon, Bob &lt;bob@example.com&gt; wrote:<br></div>' +
        '<blockquote class="gmail_quote"><div>Lunch at noon?</div></blockquote></div>',
    )
    expect(words(result.body)).toBe('Thanks, see you then')
    expect(words(result.quote)).toBe('On Mon, Bob <bob@example.com> wrote: Lunch at noon?')
  })

  it("splits Outlook's #divRplyFwdMsg and everything after it", () => {
    const result = split(
      '<div>Sounds good</div><hr>' +
        '<div id="divRplyFwdMsg"><b>From:</b> Bob<br><b>Sent:</b> Monday</div>' +
        '<div>The original text</div><div>More of it</div>',
    )
    expect(words(result.body)).toBe('Sounds good')
    expect(words(result.quote)).toBe('From: Bob Sent: Monday The original text More of it')
  })

  it('splits a cited blockquote with the attribution line above it', () => {
    const result = split('<p>Yes, Thursday works.</p><p>On Monday, Bob wrote:</p><blockquote type="cite"><p>Thursday?</p></blockquote>')
    expect(words(result.body)).toBe('Yes, Thursday works.')
    expect(result.quote).toBe('<p>On Monday, Bob wrote:</p><blockquote type="cite"><p>Thursday?</p></blockquote>')
  })

  it("splits Eigenpost's own blockquote.imapio-quote", () => {
    const result = split(
      '<p>Fine by me</p><p>On Monday, Bob wrote:</p>' +
        '<blockquote type="cite" class="imapio-quote" style="margin:0 0 0 .8ex;border-left:1px solid #ccc;padding-left:1ex"><p>Plan?</p></blockquote>',
    )
    expect(words(result.body)).toBe('Fine by me')
    expect(words(result.quote)).toBe('On Monday, Bob wrote: Plan?')
  })

  it('keeps a line above the quote that is not an attribution', () => {
    const result = split('<p>See below</p><blockquote type="cite"><p>Plan?</p></blockquote>')
    expect(words(result.body)).toBe('See below')
    expect(words(result.quote)).toBe('Plan?')
  })

  it('reads an attribution in another language', () => {
    const result = split('<p>Ja</p><p>Am Montag schrieb Bob:</p><blockquote type="cite"><p>Plan?</p></blockquote>')
    expect(words(result.body)).toBe('Ja')
    expect(words(result.quote)).toBe('Am Montag schrieb Bob: Plan?')
  })

  it('splits a quote followed only by empty lines', () => {
    const result = split('<p>Ok</p><blockquote type="cite"><p>Plan?</p></blockquote><div><br></div><p> </p>')
    expect(words(result.body)).toBe('Ok')
  })

  it('takes the outer quote of nested quotes whole', () => {
    const result = split(
      '<p>Agreed</p><p>On Tuesday, Bob wrote:</p><blockquote type="cite"><p>Earlier</p>' +
        '<p>On Monday, alice wrote:</p><blockquote type="cite"><p>Earliest</p></blockquote></blockquote>',
    )
    expect(words(result.body)).toBe('Agreed')
    expect(words(result.quote)).toBe('On Tuesday, Bob wrote: Earlier On Monday, alice wrote: Earliest')
  })

  it('takes the outer gmail_quote of nested ones', () => {
    const result = split(
      '<div>Agreed</div><div class="gmail_quote">Bob wrote:<blockquote class="gmail_quote">Earlier' +
        '<div class="gmail_quote">alice wrote:<blockquote class="gmail_quote">Earliest</blockquote></div></blockquote></div>',
    )
    expect(words(result.body)).toBe('Agreed')
    expect(words(result.quote)).toBe('Bob wrote: Earlier alice wrote: Earliest')
  })

  it('does not split an inline reply: the quote is followed by the person’s own words', () => {
    expect(
      splitHtmlQuote('<blockquote type="cite"><p>Thursday?</p></blockquote><p>Yes.</p><blockquote type="cite"><p>Noon?</p></blockquote><p>Better 1pm.</p>'),
    ).toBeNull()
  })

  it('an inline reply ending in a quote splits only that last quote', () => {
    const result = split('<blockquote type="cite"><p>Thursday?</p></blockquote><p>Yes.</p><blockquote type="cite"><p>Noon?</p></blockquote>')
    expect(words(result.body)).toBe('Thursday? Yes.')
    expect(words(result.quote)).toBe('Noon?')
  })

  it('a picture after the quote counts as the person’s own content', () => {
    expect(splitHtmlQuote('<p>Ok</p><blockquote type="cite"><p>Plan?</p></blockquote><img src="data:image/png;base64,iVBORw==" alt="">')).toBeNull()
  })

  it('returns null without a quote, or when the quote is all there is', () => {
    expect(splitHtmlQuote('<p>Hi Bob</p>')).toBeNull()
    expect(splitHtmlQuote('<p>On Monday, Bob wrote:</p><blockquote type="cite"><p>Plan?</p></blockquote>')).toBeNull()
  })

  it('returns the body as a whole document', () => {
    const result = split('<html><head><style>p{margin:0}</style></head><body><p>Ok</p><blockquote type="cite">x</blockquote></body></html>')
    expect(result.body).toMatch(/^<html><head><style>p\{margin:0\}<\/style><\/head><body><p>Ok<\/p><\/body><\/html>$/)
  })
})

describe('splitPlainQuote', () => {
  it('splits the trailing > lines with the attribution line above them', () => {
    expect(splitPlainQuote('Thanks!\n\nOn Mon, Bob wrote:\n> Lunch at noon?\n> Or 1pm?\n')).toEqual({
      body: 'Thanks!',
      quote: 'On Mon, Bob wrote:\n> Lunch at noon?\n> Or 1pm?',
    })
  })

  it('splits a quote without an attribution line', () => {
    expect(splitPlainQuote('Ok\n> a\n> b')).toEqual({ body: 'Ok', quote: '> a\n> b' })
  })

  it('keeps blank lines inside the quote, and a non-attribution line above it in the body', () => {
    expect(splitPlainQuote('Ok\nsee below\n\n> a\n\n>> b\n\n')).toEqual({ body: 'Ok\nsee below', quote: '> a\n\n>> b' })
  })

  it.each([
    'Am Mo., 27. Okt. 2026 um 10:00 Uhr schrieb Bob <bob@example.com>:',
    'Op ma 27 okt 2026 om 10:00 schreef Bob <bob@example.com>:',
    'Den 27 okt. 2026 skrev Bob <bob@example.com>:',
    'Le lun. 27 oct. 2026 à 10:00, Bob <bob@example.com> a écrit :',
    'pon., 27 paź 2026 o 10:00 Bob <bob@example.com> napisał(a):',
  ])('reads the attribution %s', (attribution) => {
    expect(splitPlainQuote(`Ok\n\n${attribution}\n> Plan?`)).toEqual({ body: 'Ok', quote: `${attribution}\n> Plan?` })
  })

  it('reads CRLF and other languages', () => {
    expect(splitPlainQuote('Ja\r\nAm Montag schrieb Bob:\r\n> Plan?')).toEqual({ body: 'Ja', quote: 'Am Montag schrieb Bob:\n> Plan?' })
  })

  it('does not split an inline reply', () => {
    expect(splitPlainQuote('> Thursday?\nYes.\n> Noon?\nBetter 1pm.')).toBeNull()
  })

  it('returns null without a quote, or when the quote is all there is', () => {
    expect(splitPlainQuote('Hi Bob\nBye')).toBeNull()
    expect(splitPlainQuote('On Mon, Bob wrote:\n> Plan?')).toBeNull()
    expect(splitPlainQuote('')).toBeNull()
  })
})

describe('snippetBeforeQuote', () => {
  it('cuts at the attribution line', () => {
    expect(snippetBeforeQuote('Works for me. On Mon, 1 Jun 2026 at 10:00, Bob <bob@example.com> wrote: > Lunch at noon?')).toBe(
      'Works for me.',
    )
  })

  it('cuts at an attribution whose verb comes first', () => {
    expect(snippetBeforeQuote('Passt. Am Montag schrieb Bob <bob@example.com>: > Mittag?')).toBe('Passt.')
  })

  it('cuts at the first > when there is no attribution', () => {
    expect(snippetBeforeQuote('Sounds good > Lunch at noon? > Or later')).toBe('Sounds good')
  })

  it('keeps a preview with no quote, and one that opens with a quote', () => {
    expect(snippetBeforeQuote('Lunch at noon?')).toBe('Lunch at noon?')
    expect(snippetBeforeQuote('> Lunch at noon? Yes, noon works')).toBe('> Lunch at noon? Yes, noon works')
  })

  it("doesn't cut at an address's closing bracket", () => {
    expect(snippetBeforeQuote('Write to <alice@example.com> for the plan')).toBe('Write to <alice@example.com> for the plan')
  })
})
