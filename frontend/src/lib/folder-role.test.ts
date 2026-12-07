import { describe, expect, it } from 'vitest'
import type { Folder } from '@eigenpost/api/types'
import {
  folderDisplayName,
  folderGroupsConversations,
  folderIgnoresReadState,
  folderListsRecipients,
  folderRole,
  ignoresReadState,
  markServerFolders,
  rejectsFolder,
  sortFolders,
  type FolderRole,
} from './folder-role'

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

describe('the Scheduled folder', () => {
  it('is the top-level folder called Scheduled, in any case', () => {
    expect(folderRole('Scheduled', [])).toBe('scheduled')
    expect(folderRole('scheduled', ['\\HasNoChildren'])).toBe('scheduled')
    expect(folderRole('SCHEDULED', [])).toBe('scheduled')
  })

  it('is not a folder of that name further down, or one with more words', () => {
    expect(folderRole('INBOX/Scheduled', [])).toBeNull()
    expect(folderRole('INBOX.Scheduled', [])).toBeNull()
    expect(folderRole('Projects/Scheduled', [])).toBeNull()
    expect(folderRole('Scheduled Posts', [])).toBeNull()
    expect(folderRole('Unscheduled', [])).toBeNull()
  })

  it('gives way to a special-use attribute', () => {
    expect(folderRole('Scheduled', ['\\Drafts'])).toBe('drafts')
  })

  it('is shown as Scheduled, right after Drafts', () => {
    expect(folderDisplayName('scheduled', folderRole('scheduled', []))).toBe('Scheduled')
    const sorted = sortFolders([folder('Sent Messages'), folder('Work'), folder('Scheduled'), folder('Drafts'), folder('INBOX')])
    expect(sorted.map((f) => f.name)).toEqual(['INBOX', 'Drafts', 'Scheduled', 'Sent Messages', 'Work'])
  })

  it('lists one row per message and has no read state', () => {
    expect(folderGroupsConversations('Scheduled', [folder('Scheduled')])).toBe(false)
    expect(folderGroupsConversations('INBOX/Scheduled', [folder('INBOX/Scheduled')])).toBe(true)
    expect(folderIgnoresReadState('Scheduled', null)).toBe(true)
  })

  it('names each message by its recipients, as Sent and the Inbox do not', () => {
    expect(folderListsRecipients('Scheduled', [folder('Scheduled')])).toBe(true)
    expect(folderListsRecipients('scheduled', null)).toBe(true)
    expect(folderListsRecipients('INBOX/Scheduled', [folder('INBOX/Scheduled')])).toBe(false)
    // A special-use attribute wins over the name.
    expect(folderListsRecipients('Scheduled', [folder('Scheduled', ['\\Drafts'])])).toBe(false)
    expect(folderListsRecipients('Sent', [folder('Sent', ['\\Sent'])])).toBe(false)
    expect(folderListsRecipients('Sent Messages', null)).toBe(false)
    expect(folderListsRecipients('INBOX', [folder('INBOX')])).toBe(false)
  })
})

describe('ignoresReadState', () => {
  it('is true only for Sent, Drafts and Scheduled', () => {
    expect(ignoresReadState('sent')).toBe(true)
    expect(ignoresReadState('drafts')).toBe(true)
    expect(ignoresReadState('scheduled')).toBe(true)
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

// These cases pin how folder names show.
describe('folderDisplayName', () => {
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

// The folder sort vectors (docs/api/folders-and-search.md#test-vectors-folder-sort).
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

describe("the bundled server's Rejects and report folders", () => {
  const special = { trash: 'Trash', archive: null, rejects: 'Rejects', reports: ['DMARC', 'TLS'] }
  const listed = ['INBOX', 'DMARC', 'Rejects', 'Work', 'Trash', 'TLS', 'Bills'].map((name) =>
    folder(name, name === 'Trash' ? ['\\Trash'] : []),
  )

  it('marks them by the names the server gives, so their roles hold anywhere', () => {
    const marked = markServerFolders(listed, special)
    const roleOf = (name: string) => {
      const found = marked.find((f) => f.name === name)
      if (found === undefined) throw new Error(`no ${name}`)
      return folderRole(found.name, found.attributes)
    }
    expect(roleOf('Rejects')).toBe('rejects')
    expect(roleOf('DMARC')).toBe('reports')
    expect(roleOf('TLS')).toBe('reports')
    expect(roleOf('Work')).toBeNull()
    expect(markServerFolders(listed, null)).toBe(listed)
  })

  it('names Rejects Refused, and report folders by their own name', () => {
    expect(folderDisplayName('Rejects', 'rejects')).toBe('Refused')
    expect(folderDisplayName('DMARC', 'reports')).toBe('DMARC')
  })

  it('sorts report folders after the person\'s own, in the server\'s order', () => {
    const sorted = sortFolders(markServerFolders(listed, special), ['Bills', 'Work'], 'Rejects').map((f) => f.name)
    expect(sorted).toEqual(['INBOX', 'Rejects', 'Trash', 'Bills', 'Work', 'DMARC', 'TLS'])
  })

  it('finds Rejects only when the server names it and it is listed', () => {
    expect(rejectsFolder(listed, special)?.name).toBe('Rejects')
    expect(rejectsFolder(listed, { trash: 'Trash', archive: null })).toBeNull()
    expect(rejectsFolder(listed.filter((f) => f.name !== 'Rejects'), special)).toBeNull()
  })
})
