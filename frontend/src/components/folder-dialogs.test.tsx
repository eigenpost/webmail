import { describe, expect, it, vi } from 'vitest'
import { folderMenuGroups, type FolderDialogs } from '@/components/folder-dialogs'
import type { Folder } from '@/lib/api-types'

const dialogs: FolderDialogs = { create: vi.fn(), rename: vi.fn(), remove: vi.fn(), deleteAll: vi.fn(), dialogs: null,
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
      ['New folder…', false],
      ['Rename…', false],
      ['Delete all…', false],
      ['Delete folder…', true],
    ])
    expect(items(folder('INBOX'))).toEqual([
      ['New folder…', false],
      ['Delete all…', false],
    ])
  })

  it('empties Trash and Spam, red because it cannot be undone', () => {
    expect(items(folder('Trash', ['\\Trash']))).toEqual([
      ['New folder…', false],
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
})
