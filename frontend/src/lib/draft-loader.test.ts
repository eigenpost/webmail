import { beforeEach, describe, expect, it, vi } from 'vitest'
import { loadDraft } from '@/lib/draft-loader'
import type { MessageStructure } from '@eigenpost/api/types'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return { ...actual, fetchStructure: vi.fn(), fetchMessagePart: vi.fn() }
})

import { fetchMessagePart, fetchStructure } from '@/lib/api'

const PNG = new Uint8Array([137, 80, 78, 71])
const PNG_DATA_URL = 'data:image/png;base64,iVBORw=='

const QUOTE_STYLE = 'margin:0 0 0 .8ex;border-left:1px solid #ccc;padding-left:1ex'

const HTML_BODY =
  '<p>Hi Bob</p>' +
  '<div class="imapio-signature"><p>Alice<br><img src="cid:logo@eigenpost" width="160"></p></div>' +
  '<p>On Monday, Bob wrote:</p>' +
  `<blockquote type="cite" class="imapio-quote" style="${QUOTE_STYLE}"><p style="color:red">Original</p><img src="cid:chart@example.org"></blockquote>`

function structure(overrides: Partial<MessageStructure> = {}): MessageStructure {
  return {
    headers: {
      from: 'Alice <alice@example.com>',
      to: 'Bob <bob@example.org>, carol@example.net',
      cc: 'dave@example.net',
      bcc: 'Erin <erin@example.com>',
      subject: 'Re: Plan',
      inReplyTo: '<m1@example.org>',
      references: '<m0@example.org> <m1@example.org>',
    },
    size: 4000,
    text: '1.1',
    html: '1.2.1',
    parts: [
      { path: '1.1', type: 'text/plain', charset: 'utf-8', size: 40, role: 'text' },
      { path: '1.2.1', type: 'text/html', charset: 'utf-8', size: 400, role: 'html' },
      { path: '1.2.2', type: 'image/png', size: 4, disposition: 'inline', filename: 'logo.png', contentId: 'logo@eigenpost', role: 'inline' },
      { path: '1.2.3', type: 'image/png', size: 4, disposition: 'inline', filename: 'chart.png', contentId: 'chart@example.org', role: 'inline' },
      { path: '2', type: 'application/pdf', size: 48213, disposition: 'attachment', filename: 'plan.pdf', role: 'attachment' },
    ],
    ...overrides,
  }
}

function serveParts(parts: Record<string, string | Uint8Array>) {
  vi.mocked(fetchMessagePart).mockImplementation(async (_account, _folder, _uid, path) => {
    const body = parts[path]
    if (body === undefined) throw new Error(`unexpected part ${path}`)
    const bytes = typeof body === 'string' ? new TextEncoder().encode(body) : body
    return { bytes: new Uint8Array(bytes), contentType: typeof body === 'string' ? 'text/html; charset=utf-8' : 'image/png' }
  })
}

beforeEach(() => {
  vi.mocked(fetchStructure).mockReset()
  vi.mocked(fetchMessagePart).mockReset()
})

describe('loadDraft', () => {
  it('reads headers, keeps attachments by path and never fetches the whole message', async () => {
    vi.mocked(fetchStructure).mockResolvedValue(structure())
    serveParts({ '1.1': 'Hi Bob', '1.2.1': HTML_BODY, '1.2.2': PNG, '1.2.3': PNG })

    const values = await loadDraft('acct-1', 'Drafts', 812, 7)

    expect(fetchStructure).toHaveBeenCalledWith('acct-1', 'Drafts', 812, 7)
    expect(values).toMatchObject({
      to: 'Bob <bob@example.org>, carol@example.net',
      cc: 'dave@example.net',
      bcc: 'Erin <erin@example.com>',
      subject: 'Re: Plan',
      inReplyTo: '<m1@example.org>',
      references: ['<m0@example.org>', '<m1@example.org>'],
    })
    expect(values.draft?.uid).toBe(812)
    expect(values.draft?.folder).toBe('Drafts')
    expect(values.draft?.kept).toEqual([
      {
        filename: 'logo.png',
        mimeType: 'image/png',
        contentId: 'logo@eigenpost',
        kept: { path: '1.2.2', filename: 'logo.png', mimeType: 'image/png', size: 4, contentId: 'logo@eigenpost' },
      },
      {
        filename: 'chart.png',
        mimeType: 'image/png',
        contentId: 'chart@example.org',
        kept: { path: '1.2.3', filename: 'chart.png', mimeType: 'image/png', size: 4, contentId: 'chart@example.org' },
      },
      {
        filename: 'plan.pdf',
        mimeType: 'application/pdf',
        contentId: undefined,
        kept: { path: '2', filename: 'plan.pdf', mimeType: 'application/pdf', size: 48213, contentId: null },
      },
    ])
    const fetched = vi.mocked(fetchMessagePart).mock.calls.map((call) => call[3]).sort()
    // The bodies and the pictures they show; not the attachment, never "-".
    expect(fetched).toEqual(['1.1', '1.2.1', '1.2.2', '1.2.3'])
    expect(values.attachments).toBeUndefined()
  })

  it('shows body pictures as data: URLs that remember their part, and the quote as the placeholder', async () => {
    vi.mocked(fetchStructure).mockResolvedValue(structure())
    serveParts({ '1.1': 'Hi Bob', '1.2.1': HTML_BODY, '1.2.2': PNG, '1.2.3': PNG })

    const values = await loadDraft('acct-1', 'Drafts', 812, 7)

    const doc = new DOMParser().parseFromString(values.html ?? '', 'text/html')
    const img = doc.querySelector('.imapio-signature img')
    expect(img?.getAttribute('src')).toBe(PNG_DATA_URL)
    expect(img?.getAttribute('data-cid')).toBe('logo@eigenpost')
    expect(doc.querySelector('blockquote')).toBeNull()
    expect(values.html).toBe(
      '<p>Hi Bob</p>' +
        `<div class="imapio-signature"><p>Alice<br><img src="${PNG_DATA_URL}" width="160" data-cid="logo@eigenpost"></p></div>` +
        '<p>On Monday, Bob wrote:</p><div data-imapio-quote=""></div>',
    )
    // The quote keeps its own markup and its cid: pictures, shown from cidImages.
    expect(values.quote?.html).toBe('<p style="color:red">Original</p><img src="cid:chart@example.org">')
    expect(values.quote?.allowRemote).toBe(false)
    expect(values.quote?.cidImages.get('chart@example.org')).toBe(PNG_DATA_URL)
    expect(values.quote?.inlineFiles).toEqual([])
    // Plain compose gets the saved text part.
    expect(values.body).toBe('Hi Bob')
  })

  it('attaches original.html when the body has markup the editor would drop', async () => {
    const html = '<table><tr><td style="color:red">A</td></tr></table><p>Hi</p>'
    vi.mocked(fetchStructure).mockResolvedValue(structure({ text: undefined, parts: structure().parts.slice(1, 2) }))
    serveParts({ '1.2.1': html })

    const values = await loadDraft('acct-1', 'Drafts', 812, 7)

    expect(values.attachments).toHaveLength(1)
    const [file] = values.attachments ?? []
    expect(file.name).toBe('original.html')
    expect(file.type).toBe('text/html')
    expect(await file.text()).toBe(html)
    expect(values.body).toBe('')
  })

  it('a plain-text draft opens with its text and no HTML', async () => {
    vi.mocked(fetchStructure).mockResolvedValue(
      structure({ html: undefined, headers: { to: 'bob@example.org', subject: 'Plan' }, parts: structure().parts.slice(0, 1) }),
    )
    serveParts({ '1.1': 'Hi Bob\n\n-- \nAlice' })

    const values = await loadDraft('acct-1', 'Drafts', 9, undefined)

    expect(values.body).toBe('Hi Bob\n\n-- \nAlice')
    expect(values.html).toBeUndefined()
    expect(values.cc).toBeUndefined()
    expect(values.bcc).toBeUndefined()
    expect(values.draft?.kept).toEqual([])
  })
})
