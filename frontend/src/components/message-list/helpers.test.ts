import { describe, expect, it } from 'vitest'
import { ApiError } from '@/lib/api'
import type { Folder, ScheduledItem } from '@eigenpost/api/types'
import { describeActionError, isComposeOnlyFolder, orderBySendAt } from './helpers'

describe('describeActionError', () => {
  it("says an unanswered request reached nobody, not fetch's own words", () => {
    expect(describeActionError(new TypeError('Failed to fetch'))).toBe('Server unreachable')
  })

  it('names the server saying so the same way', () => {
    expect(describeActionError(new ApiError({ status: 502, code: 'imap_unavailable', message: 'x' }))).toBe('Server unreachable')
  })

  it('keeps any other error its message', () => {
    expect(describeActionError(new Error('Nope'))).toBe('Nope')
  })
})

function folder(name: string, attributes: string[] = []): Folder {
  return { name, delimiter: '/', attributes, uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 }
}

describe('isComposeOnlyFolder', () => {
  it('keeps Scheduled out of Move to, as Sent and Drafts', () => {
    expect(isComposeOnlyFolder(folder('Scheduled'))).toBe(true)
    expect(isComposeOnlyFolder(folder('Sent', ['\\Sent']))).toBe(true)
    expect(isComposeOnlyFolder(folder('Drafts'))).toBe(true)
  })

  it('leaves other folders as targets, a nested Scheduled among them', () => {
    expect(isComposeOnlyFolder(folder('INBOX/Scheduled'))).toBe(false)
    expect(isComposeOnlyFolder(folder('Archive'))).toBe(false)
    expect(isComposeOnlyFolder(folder('Projects'))).toBe(false)
  })
})

describe('orderBySendAt', () => {
  const row = (uid: number, rowFolder = 'Scheduled') => ({ folder: rowFolder, message: { uid } })
  const item = (uid: number, sendAt: string): ScheduledItem => ({
    uid,
    uidValidity: 3,
    sendAt,
    state: 'waiting',
    failure: null,
  })
  const schedule = new Map<number, ScheduledItem>([
    [1, item(1, '2026-12-03T08:00:00Z')],
    [2, item(2, '2026-11-30T08:00:00Z')],
    [3, item(3, '2026-12-01T08:00:00+01:00')],
    [6, item(6, 'not a time')],
  ])
  const scheduleOf = (rowFolder: string, uid: number) => (rowFolder === 'Scheduled' ? schedule.get(uid) : undefined)

  it('puts the earliest send time first, comparing instants', () => {
    expect(orderBySendAt([row(1), row(2), row(3)], scheduleOf).map((r) => r.message.uid)).toEqual([2, 3, 1])
  })

  it('keeps rows without a schedule after, in their own order', () => {
    const rows = [row(5), row(1), row(4), row(6), row(2)]
    expect(orderBySendAt(rows, scheduleOf).map((r) => r.message.uid)).toEqual([2, 1, 5, 4, 6])
  })

  it('keeps the order of rows that go at the same time', () => {
    const same = new Map([
      [7, item(7, '2026-12-01T08:00:00Z')],
      [8, item(8, '2026-12-01T09:00:00+01:00')],
    ])
    const rows = [row(8), row(7)]
    expect(orderBySendAt(rows, (_, uid) => same.get(uid)).map((r) => r.message.uid)).toEqual([8, 7])
  })

  it('leaves the rows it was given alone', () => {
    const rows = [row(1), row(2)]
    orderBySendAt(rows, scheduleOf)
    expect(rows.map((r) => r.message.uid)).toEqual([1, 2])
  })
})
