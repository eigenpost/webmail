import { fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MessageHeader, type HeaderAddress, type MessageHeaderProps } from '@/components/message-header'
import { formatFullDate, formatMessageDate } from '@/lib/format-date'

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
    expect(screen.getByText(summary)).toBeInTheDocument()
  })

  it('expands to the full From, To and Cc', () => {
    renderHeader({ to: [me], cc: [bob, carol] })
    const toggle = screen.getByRole('button', { expanded: false })
    expect(screen.queryByText('Cc')).not.toBeInTheDocument()

    fireEvent.click(toggle)

    expect(toggle).toHaveAttribute('aria-expanded', 'true')
    expect(screen.getByText('From')).toBeInTheDocument()
    expect(screen.getByText('Alice <alice@example.com>')).toBeInTheDocument()
    expect(screen.getByText('me@example.com')).toBeInTheDocument()
    expect(screen.getByText('Bob <bob@example.org>, carol@example.net')).toBeInTheDocument()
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

  it('holds the sender line while the sender is not known', () => {
    renderHeader({ from: null })
    expect(screen.queryByText('Alice')).not.toBeInTheDocument()
    expect(screen.queryByText('Unknown sender')).not.toBeInTheDocument()
  })
})
