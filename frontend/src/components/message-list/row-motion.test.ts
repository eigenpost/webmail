import { renderHook } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'
import type { MessageSummary } from '@eigenpost/api/types'
import { keyOf, type ListRow } from './list-state'
import { useRowMotion } from './row-motion'

function row(uid: number): ListRow {
  const message: MessageSummary = {
    uid,
    envelope: {
      from: [{ name: '', mailbox: 'alice', host: 'example.org', email: 'alice@example.org' }],
      to: [{ name: '', mailbox: 'bob', host: 'example.com', email: 'bob@example.com' }],
      subject: `Message ${uid}`,
      date: `2026-07-01T${String(uid % 24).padStart(2, '0')}:00:00Z`,
    },
    flags: [],
    size: 100 + uid,
    snippet: '',
    hasAttachments: false,
  }
  return { folder: 'INBOX', message }
}

/** A list viewport laid out like the page: every row 40 px tall, all of them on screen. jsdom
 * has no layout, so the rectangles are given. */
function viewportFor(rows: ListRow[]): HTMLElement {
  const viewport = document.createElement('div')
  viewport.getBoundingClientRect = () => new DOMRect(0, 0, 400, 4000)
  rows.forEach((item, index) => {
    const el = document.createElement('div')
    el.dataset.rowKey = keyOf(item)
    el.getBoundingClientRect = () => new DOMRect(0, index * 40, 400, 40)
    viewport.appendChild(el)
  })
  document.body.appendChild(viewport)
  return viewport
}

afterEach(() => {
  document.body.innerHTML = ''
})

function track(rows: ListRow[]) {
  const viewport = viewportFor(rows)
  return renderHook((props: { rows: ListRow[] }) => useRowMotion({ rows: props.rows, source: 'INBOX', viewport, held: () => false }), {
    initialProps: { rows },
  })
}

const leaving = (shown: { motion: string | null }[]) => shown.filter((item) => item.motion === 'leaving').length

describe('useRowMotion', () => {
  it('keeps a few rows that leave on screen drawn while they collapse', () => {
    const rows = Array.from({ length: 30 }, (_, index) => row(index + 1))
    const { result, rerender } = track(rows)
    rerender({ rows: rows.slice(2) })
    expect(leaving(result.current.shown)).toBe(2)
    expect(result.current.shown).toHaveLength(30)
  })

  it('drops more than ten rows at once, with no row motion', () => {
    const rows = Array.from({ length: 30 }, (_, index) => row(index + 1))
    const { result, rerender } = track(rows)
    rerender({ rows: rows.slice(25) })
    expect(leaving(result.current.shown)).toBe(0)
    expect(result.current.shown.map((item) => item.key)).toEqual(rows.slice(25).map(keyOf))
  })

  it('opens up a few rows that come back', () => {
    const rows = Array.from({ length: 30 }, (_, index) => row(index + 1))
    const { result, rerender } = track(rows)
    rerender({ rows: rows.slice(2) })
    rerender({ rows })
    expect(result.current.shown.filter((item) => item.motion === 'entering')).toHaveLength(2)
  })

  it('opens up no rows when many come back at once', () => {
    const rows = Array.from({ length: 30 }, (_, index) => row(index + 1))
    const { result, rerender } = track(rows)
    rerender({ rows: rows.slice(25) })
    rerender({ rows })
    expect(result.current.shown.filter((item) => item.motion === 'entering')).toHaveLength(0)
  })
})
