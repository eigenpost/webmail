import { describe, expect, it, vi } from 'vitest'
import { folderMenuGroups, type FolderDialogs } from '@/components/folder-dialogs'
import type { Folder } from '@/lib/api-types'

const dialogs: FolderDialogs = { create: vi.fn(), createIn: vi.fn(), rename: vi.fn(), remove: vi.fn(), deleteAll: vi.fn(), dialogs: null,
  moveTargets: () => [], move: vi.fn(), setSubscribed: vi.fn(),
  order: { own: [], move: vi.fn(), moveUp: vi.fn(), moveDown: vi.fn(), rename: vi.fn() } }

function folder(name: string, attributes: string[] = [], exists = 3): Folder {
  return { name, delimiter: '/', attributes, uidValidity: 1, exists, unseen: 0, uidNext: 1 }
}

/** Label, and whether it is red, per item. */
function items(target: Folder) {
  return folderMenuGroups(target, { trash: 'Trash', archive: null }, dialogs, false)
    .flat()
    .map((action) => [action.label, action.destructive === true])
}

describe('folderMenuGroups', () => {
  it('offers rename and delete only on a folder the person made', () => {
    expect(items(folder('Receipts'))).toEqual([
      ['New subfolder…', false],
      ['Rename…', false],
      ['Delete all…', false],
      ['Delete folder…', true],
    ])
    expect(items(folder('INBOX'))).toEqual([
      ['New subfolder…', false],
      ['Delete all…', false],
    ])
  })

  it('empties Trash and Spam, red because it cannot be undone', () => {
    expect(items(folder('Trash', ['\\Trash']))).toEqual([
      ['New subfolder…', false],
      ['Empty Trash…', true],
    ])
    expect(items(folder('Junk', ['\\Junk']))).toContainEqual(['Empty Spam…', true])
  })

  it('greys out Delete all in an empty folder', () => {
    const deleteAll = folderMenuGroups(folder('Receipts', [], 0), null, dialogs, false)
      .flat()
      .find((action) => action.id === 'deleteAll')
    expect(deleteAll?.disabled).toBe(true)
  })

  it('offers Mark all as read where read state means something, disabled with nothing unread', () => {
    const markAllRead = vi.fn()
    const menu = (target: Folder) => folderMenuGroups(target, null, dialogs, false, { markAllRead }).flat()
    const inbox = menu({ ...folder('INBOX'), unseen: 4 }).find((action) => action.id === 'markAllRead')
    expect(inbox?.label).toBe('Mark all as read')
    expect(inbox?.disabled).toBe(false)
    inbox?.run()
    expect(markAllRead).toHaveBeenCalledWith(expect.objectContaining({ name: 'INBOX' }))
    expect(menu(folder('Receipts')).find((action) => action.id === 'markAllRead')?.disabled).toBe(true)
    expect(menu(folder('Sent', ['\\Sent'])).some((action) => action.id === 'markAllRead')).toBe(false)
  })

  it('moves the person’s own folders up and down, not past either end', () => {
    const order = { own: ['Bills', 'Receipts', 'Work'], move: vi.fn(), moveUp: vi.fn(), moveDown: vi.fn(), rename: vi.fn() }
    const menu = (name: string) => folderMenuGroups(folder(name), null, { ...dialogs, order }, false).flat()
    const middle = menu('Receipts')
    expect(middle.find((action) => action.id === 'moveUp')?.disabled).toBe(false)
    middle.find((action) => action.id === 'moveDown')?.run()
    expect(order.moveDown).toHaveBeenCalledWith('Receipts')
    expect(menu('Bills').find((action) => action.id === 'moveUp')?.disabled).toBe(true)
    expect(menu('Work').find((action) => action.id === 'moveDown')?.disabled).toBe(true)
    expect(menu('INBOX').some((action) => action.id === 'moveUp')).toBe(false)
  })
})
