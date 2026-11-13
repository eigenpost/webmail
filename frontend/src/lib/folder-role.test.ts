import { describe, expect, it } from 'vitest'
import type { Folder } from '@/lib/api-types'
import { folderDisplayName, folderIgnoresReadState, folderRole, ignoresReadState, sortFolders, type FolderRole } from './folder-role'

function folder(name: string, attributes: string[] = []): Folder {
  return { name, delimiter: '/', attributes, uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 }
}

describe('folderRole', () => {
  it('takes the special-use attribute over the name', () => {
    expect(folderRole('Sent Items', ['\\HasNoChildren', '\\Trash'])).toBe('trash')
    expect(folderRole('Projects', ['\\Sent'])).toBe('sent')
    expect(folderRole('Mail', ['\\Drafts'])).toBe('drafts')
    expect(folderRole('Spam?', ['\\Archive'])).toBe('archive')
    expect(folderRole('[Gmail]/All Mail', ['\\All'])).toBe('all')
    expect(folderRole('[Gmail]/Starred', ['\\Flagged'])).toBe('flagged')
    expect(folderRole('Bulk', ['\\Junk'])).toBe('junk')
  })

  it('falls back to the name', () => {
    expect(folderRole('INBOX', [])).toBe('inbox')
    expect(folderRole('Inbox', ['\\HasNoChildren'])).toBe('inbox')
    expect(folderRole('Sent Messages', [])).toBe('sent')
    expect(folderRole('Drafts', [])).toBe('drafts')
    expect(folderRole('Deleted Items', [])).toBe('trash')
    expect(folderRole('Trash', [])).toBe('trash')
    expect(folderRole('Spam', [])).toBe('junk')
    expect(folderRole('Junk E-mail', [])).toBe('junk')
    expect(folderRole('Archive', [])).toBe('archive')
  })

  it('matches whole words of the last path segment', () => {
    expect(folderRole('[Gmail]/Sent Mail', [])).toBe('sent')
    expect(folderRole('INBOX.Sent Items', [])).toBe('sent')
    expect(folderRole('Deleted Items', [])).toBe('trash')
    expect(folderRole('Deleted Messages', [])).toBe('trash')
    expect(folderRole('Bin', [])).toBe('trash')
    expect(folderRole('Drafts', [])).toBe('drafts')
    expect(folderRole('Draft', [])).toBe('drafts')
    expect(folderRole('Archive 2025', [])).toBe('archive')
    expect(folderRole('Archives', [])).toBe('archive')
    expect(folderRole('Spam', [])).toBe('junk')
    expect(folderRole('sent', [])).toBe('sent')
  })

  it('returns null for a custom folder', () => {
    expect(folderRole('Projects', [])).toBeNull()
    expect(folderRole('INBOX/Receipts', ['\\HasNoChildren'])).toBeNull()
    expect(folderRole('Presentations', [])).toBeNull()
    expect(folderRole('Consent Forms', [])).toBeNull()
    expect(folderRole('Spammers Club', [])).toBeNull()
    expect(folderRole('Sent/Receipts', [])).toBeNull()
    expect(folderRole('Recycle Bin Ideas', [])).toBeNull()
    expect(folderRole('Archived', [])).toBeNull()
  })
})

describe('ignoresReadState', () => {
  it('is true only for Sent and Drafts', () => {
    expect(ignoresReadState('sent')).toBe(true)
    expect(ignoresReadState('drafts')).toBe(true)
    for (const role of ['inbox', 'trash', 'junk', 'archive', 'all', 'flagged', null] as const) {
      expect(ignoresReadState(role)).toBe(false)
    }
  })

  it('uses a listed folder\'s attributes, else its name', () => {
    const folders = [folder('Outbox', ['\\Sent']), folder('Sent', ['\\Archive'])]
    expect(folderIgnoresReadState('Outbox', folders)).toBe(true)
    expect(folderIgnoresReadState('Sent', folders)).toBe(false)
    expect(folderIgnoresReadState('Drafts', null)).toBe(true)
    expect(folderIgnoresReadState('INBOX', folders)).toBe(false)
  })
})

describe('folderDisplayName (contract vectors, specs/019 contracts/ui.md)', () => {
  it.each<[string, FolderRole | null, string]>([
    ['INBOX', 'inbox', 'Inbox'],
    ['Sent Items', 'sent', 'Sent'],
    ['[Gmail]/Sent Mail', 'sent', 'Sent'],
    ['Junk E-mail', 'junk', 'Spam'],
    ['Deleted Items', 'trash', 'Trash'],
    ['Projects/2026', null, '2026'],
    ['Receipts', null, 'Receipts'],
  ])('%s (%s) → %s', (name, role, expected) => {
    expect(folderDisplayName(name, role)).toBe(expected)
  })

  it('gives the server name its role from folderRole', () => {
    expect(folderDisplayName('INBOX.Sent Items', folderRole('INBOX.Sent Items', []))).toBe('Sent')
    expect(folderDisplayName('Bulk', folderRole('Bulk', ['\\Junk']))).toBe('Spam')
    expect(folderDisplayName('INBOX/Receipts', folderRole('INBOX/Receipts', []))).toBe('Receipts')
  })
})

// The sort vectors in specs/031-quality-of-life/contracts/quality-of-life.md §5.
describe('sortFolders (contract vectors)', () => {
  const names = (list: string[], order: string[] | null) =>
    sortFolders(
      list.map((name) => folder(name, name === 'Trash' ? ['\\Trash'] : [])),
      order,
    ).map((f) => f.name)

  it.each([
    [['Trash', 'Work', 'INBOX', 'Bills'], null, ['INBOX', 'Trash', 'Work', 'Bills']],
    [['Trash', 'Work', 'INBOX', 'Bills'], ['Bills', 'Work'], ['INBOX', 'Trash', 'Bills', 'Work']],
    [['Work', 'Bills', 'Notes'], ['Bills'], ['Bills', 'Work', 'Notes']],
    [['Work', 'Bills'], ['Old', 'Bills', 'Work'], ['Bills', 'Work']],
    [['INBOX', 'Work'], ['INBOX', 'Work'], ['INBOX', 'Work']],
  ])('%j with %j shows %j', (list, order, want) => {
    expect(names(list, order)).toEqual(want)
  })
})
