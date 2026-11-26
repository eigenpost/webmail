import { fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MessageHeader, type HeaderAddress, type MessageHeaderProps } from '@/components/message-header'
import { formatFullDate, formatMessageDate } from '@/lib/format-date'
import { PreferencesContext } from '@/context/preferences-context'

const me: HeaderAddress = { name: '', email: 'me@example.com' }
const alice: HeaderAddress = { name: 'Alice', email: 'alice@example.com' }
const bob: HeaderAddress = { name: 'Bob', email: 'bob@example.org' }
const carol: HeaderAddress = { name: '', email: 'carol@example.net' }

// A fixed local "now" so the friendly date is deterministic.
const NOW = new Date(2026, 9, 22, 15, 0)
const SENT = new Date(2026, 9, 22, 11, 21).toISOString()

function renderHeader(props: Partial<MessageHeaderProps> = {}) {
  return render(
    <MessageHeader
      subject="Quarterly numbers"
      from={[alice]}
      to={[me]}
      cc={[]}
      date={SENT}
      ownAddresses={['Me@Example.com']}
      {...props}
    />,
  )
}

describe('MessageHeader (spec 019 R6)', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(NOW)
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('puts the subject first as the heading', () => {
    renderHeader()
    expect(screen.getByRole('heading', { level: 1, name: 'Quarterly numbers' })).toHaveClass('text-2xl', 'font-semibold')
  })

  it('shows the sender by name with the address as its title', () => {
    renderHeader()
    expect(screen.getByText('Alice')).toHaveAttribute('title', 'Alice <alice@example.com>')
  })

  it("names the person's own message `me` in a conversation card, the address kept", () => {
    const own: HeaderAddress = { name: 'Me Myself', email: 'me@example.com' }
    renderHeader({ subject: undefined, from: [own], to: [alice], onCollapse: vi.fn(), card: true })
    expect(screen.getByText('me')).toHaveAttribute('title', 'Me Myself <me@example.com>')
    fireEvent.click(screen.getByRole('button', { name: /to Alice/ }))
    expect(screen.getByText('Me Myself')).toBeInTheDocument()
    expect(screen.getByText('me@example.com')).toBeInTheDocument()
  })

  it('keeps the own name outside a card', () => {
    renderHeader({ from: [{ name: 'Me Myself', email: 'me@example.com' }] })
    expect(screen.getByText('Me Myself')).toBeInTheDocument()
  })

  it('shows the address when the sender has no name', () => {
    renderHeader({ from: [carol] })
    expect(screen.getByText('carol@example.net')).toBeInTheDocument()
  })

  it.each<[string, HeaderAddress[], HeaderAddress[], string]>([
    ['one own address', [me], [], 'to me'],
    ['someone else', [bob], [], 'to Bob'],
    ['three people, cc included', [alice], [bob, carol], 'to Alice, +2'],
    ['me first of two', [me, bob], [], 'to me, +1'],
    ['a nameless recipient', [carol], [], 'to carol@example.net'],
  ])('collapses recipients: %s', (_case, to, cc, summary) => {
    renderHeader({ to, cc })
    // The name sits in its own <bdi>, so the line is matched by its whole text.
    expect(
      screen.getByText((_, element) => element?.classList.contains('truncate') === true && element.textContent === summary),
    ).toBeInTheDocument()
  })

  // A name in another script keeps its own direction without reordering the sentence around it.
  it.each<[string, HeaderAddress[], string]>([
    ['one recipient', [bob], 'to Bob'],
    ['several', [bob, alice], 'to Bob, +1'],
  ])('isolates the name in "to …" in a <bdi>: %s', (_case, to, summary) => {
    renderHeader({ to })
    const name = screen.getByText('Bob', { selector: 'bdi' })
    expect(name.parentElement).toHaveTextContent(summary, { normalizeWhitespace: true })
  })

  it('lets the sender name take its own direction', () => {
    renderHeader()
    expect(screen.getByText('Alice')).toHaveAttribute('dir', 'auto')
  })

  it('expands to the full From, To and Cc, one person a line', () => {
    renderHeader({ to: [me], cc: [bob, carol] })
    const toggle = screen.getByRole('button', { expanded: false })
    expect(screen.queryByText('Cc')).not.toBeInTheDocument()

    fireEvent.click(toggle)

    expect(toggle).toHaveAttribute('aria-expanded', 'true')
    // Each line: the name, then the address; an address alone when there is no name.
    const lines = (label: string) =>
      Array.from(screen.getByText(label).nextElementSibling?.children ?? []).map((line) =>
        Array.from(line.children).map((part) => part.textContent),
      )
    expect(lines('From')).toEqual([['Alice', 'alice@example.com']])
    expect(lines('To')).toEqual([['me@example.com']])
    expect(lines('Cc')).toEqual([['Bob', 'bob@example.org'], ['carol@example.net']])
  })

  it('shows the friendly date with the full date and time as its title', () => {
    renderHeader()
    const time = screen.getByText(formatMessageDate(SENT, NOW))
    expect(time.textContent).toMatch(/^Today /)
    expect(time.tagName).toBe('TIME')
    expect(time).toHaveAttribute('dateTime', SENT)
    expect(time).toHaveAttribute('title', formatFullDate(SENT))
  })

  it('has no date line without a date', () => {
    const { container } = renderHeader({ date: '' })
    expect(container.querySelector('time')).toBeNull()
  })

  it('puts the date on the sender line, beside the name (019 R13)', () => {
    renderHeader()
    const time = screen.getByText(formatMessageDate(SENT, NOW))
    expect(time.parentElement).toBe(screen.getByText('Alice').parentElement)
  })

  it('on a phone clamps an 18 px subject to two lines and keeps the whole subject as its title (019 R15)', () => {
    const subject = 'Quarterly numbers for every region, with the long appendix nobody reads'
    renderHeader({ subject, compact: true })
    const heading = screen.getByRole('heading', { level: 1, name: subject })
    expect(heading).toHaveClass('text-lg', 'line-clamp-2')
    expect(heading).not.toHaveClass('text-2xl')
    expect(heading).toHaveAttribute('title', subject)
  })

  it('decodes the subject in the phone title too', () => {
    renderHeader({ subject: '=?UTF-8?Q?Caf=C3=A9_menu?=', compact: true })
    expect(screen.getByRole('heading', { level: 1, name: 'Café menu' })).toHaveAttribute('title', 'Café menu')
  })

  it('wider than a phone the subject is 24 px, unclamped and without a title', () => {
    renderHeader()
    const heading = screen.getByRole('heading', { level: 1, name: 'Quarterly numbers' })
    expect(heading).toHaveClass('text-2xl')
    expect(heading).not.toHaveClass('line-clamp-2')
    expect(heading).not.toHaveAttribute('title')
  })

  it('holds the sender line while the sender is not known', () => {
    renderHeader({ from: null })
    expect(screen.queryByText('Alice')).not.toBeInTheDocument()
    expect(screen.queryByText('Unknown sender')).not.toBeInTheDocument()
  })
})

describe('MessageHeader recipients preference (spec 020 R11)', () => {
  function renderExpanded(recipientsExpanded: boolean) {
    return render(
      <PreferencesContext value={{ preferences: { recipientsExpanded }, setPreference: vi.fn(), resetLayout: vi.fn(), setFolderOrder: vi.fn(), setNotifyFolders: vi.fn() }}>
        <MessageHeader subject="Plans" from={[alice]} to={[me, bob]} cc={[carol]} date={SENT} ownAddresses={['me@example.com']} />
      </PreferencesContext>,
    )
  }

  it('expanded: the full To and Cc show when the message opens', () => {
    renderExpanded(true)

    const toggle = screen.getByRole('button', { expanded: true })
    expect(toggle).toHaveAttribute('aria-controls')
    expect(screen.getByText('bob@example.org', { exact: false })).toBeInTheDocument()
    expect(screen.getByText('carol@example.net', { exact: false })).toBeInTheDocument()

    fireEvent.click(toggle)
    expect(screen.getByRole('button', { expanded: false })).toBeInTheDocument()
    expect(screen.queryByText('carol@example.net', { exact: false })).not.toBeInTheDocument()
  })

  it('collapsed (default): only the summary shows', () => {
    renderExpanded(false)

    expect(screen.getByRole('button', { expanded: false })).toBeInTheDocument()
    expect(screen.queryByText('carol@example.net', { exact: false })).not.toBeInTheDocument()
  })

  it('collapses a card from the chevron only, never from the name', () => {
    const onCollapse = vi.fn()
    renderHeader({ subject: undefined, onCollapse, card: true })
    fireEvent.click(screen.getByText('Alice'))
    expect(onCollapse).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('button', { name: 'Collapse' }))
    expect(onCollapse).toHaveBeenCalledOnce()
  })

  it('offers no chevron when nothing collapses', () => {
    renderHeader()
    expect(screen.queryByRole('button', { name: 'Collapse' })).not.toBeInTheDocument()
  })
})
