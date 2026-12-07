import { describe, expect, it } from 'vitest'
import { t } from '@/i18n'
import type { Action, Condition, Folder, Rule } from '@eigenpost/api/types'
import {
  emptyAction,
  filterFolderLabel,
  newRule,
  ruleFromMessage,
  ruleIsValid,
  ruleSentence,
  trimRule,
  validateRule,
} from './filter-rules'

function folder(name: string, attributes: string[] = []): Folder {
  return { name, delimiter: '/', attributes, uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 }
}

function rule(overrides: Partial<Rule> = {}): Rule {
  return {
    id: 'r1',
    name: '',
    on: true,
    match: 'all',
    conditions: [{ field: 'from', op: 'contains', value: 'news@example.com' }],
    actions: [{ type: 'read' }],
    ...overrides,
  }
}

const sameName = (name: string) => name

describe('ruleSentence', () => {
  it.each<[Condition, string]>([
    [{ field: 'from', op: 'contains', value: 'a@example.com' }, 'From contains “a@example.com”'],
    [{ field: 'to_cc', op: 'not_contains', value: 'x' }, "To or Cc doesn't contain “x”"],
    [{ field: 'subject', op: 'is', value: 'Invoice' }, 'Subject is “Invoice”'],
    [{ field: 'list', op: 'contains', value: 'dev.example.org' }, 'Mailing list contains “dev.example.org”'],
  ])('reads a condition on %o', (condition, text) => {
    expect(ruleSentence(rule({ conditions: [condition] }), t, sameName)).toBe(`When ${text}, mark as read`)
  })

  it.each<[Action, string]>([
    [{ type: 'move', folder: 'News' }, 'move to News'],
    [{ type: 'read' }, 'mark as read'],
    [{ type: 'flag' }, 'flag'],
    [{ type: 'delete' }, 'delete'],
    [{ type: 'forward', address: 'bob@example.org' }, 'forward a copy to bob@example.org'],
    [{ type: 'stop' }, 'stop applying later rules'],
  ])('reads the action %o', (action, text) => {
    expect(ruleSentence(rule({ actions: [action] }), t, sameName)).toBe(`When From contains “news@example.com”, ${text}`)
  })

  it('joins all conditions with and, any with or, and the actions with and', () => {
    const conditions: Condition[] = [
      { field: 'from', op: 'is', value: 'a@example.org' },
      { field: 'from', op: 'is', value: 'b@example.org' },
    ]
    const actions: Action[] = [{ type: 'move', folder: 'News' }, { type: 'read' }, { type: 'stop' }]

    expect(ruleSentence(rule({ match: 'all', conditions, actions }), t, sameName)).toBe(
      'When From is “a@example.org” and From is “b@example.org”, move to News, mark as read, and stop applying later rules',
    )
    expect(ruleSentence(rule({ match: 'any', conditions, actions: [{ type: 'flag' }] }), t, sameName)).toBe(
      'When From is “a@example.org” or From is “b@example.org”, flag',
    )
  })

  it('names the folder through folderName', () => {
    const sentence = ruleSentence(rule({ actions: [{ type: 'move', folder: 'INBOX/News' }] }), t, (name) => `[${name}]`)
    expect(sentence).toBe('When From contains “news@example.com”, move to [INBOX/News]')
  })
})

describe('filterFolderLabel', () => {
  it('names a special folder in the active language', () => {
    expect(filterFolderLabel('INBOX', null)).toBe('Inbox')
    expect(filterFolderLabel('Bin', [folder('Bin', ['\\Trash'])])).toBe('Trash')
  })

  it('shows any other folder by its full path, listed or not', () => {
    expect(filterFolderLabel('Work/Projects', [folder('Work/Projects')])).toBe('Work/Projects')
    expect(filterFolderLabel('Gone/Old', [folder('INBOX')])).toBe('Gone/Old')
    expect(filterFolderLabel('Gone/Old', undefined)).toBe('Gone/Old')
  })
})

describe('newRule', () => {
  it('is on, matches all, has one empty From condition and no action', () => {
    const fresh = newRule()
    expect(fresh).toEqual({
      id: expect.stringMatching(/^r[0-9a-f]{12}$/),
      name: '',
      on: true,
      match: 'all',
      conditions: [{ field: 'from', op: 'contains', value: '' }],
      actions: [],
    })
  })

  it('gets a fresh id each time', () => {
    expect(newRule().id).not.toBe(newRule().id)
  })
})

describe('ruleFromMessage', () => {
  it('makes From is <sender>, trimmed', () => {
    const made = ruleFromMessage({ from: { email: '  alice@example.com ' } })
    expect(made.conditions).toEqual([{ field: 'from', op: 'is', value: 'alice@example.com' }])
    expect(made.actions).toEqual([])
    expect(made.on).toBe(true)
    expect(made.match).toBe('all')
  })
})

describe('emptyAction', () => {
  it('gives move a folder and forward an address', () => {
    expect(emptyAction('move')).toEqual({ type: 'move', folder: '' })
    expect(emptyAction('forward')).toEqual({ type: 'forward', address: '' })
    expect(emptyAction('stop')).toEqual({ type: 'stop' })
  })
})

describe('validateRule', () => {
  const condition: Condition = { field: 'subject', op: 'contains', value: 'x' }
  const repeat = <T,>(item: T, count: number): T[] => Array.from({ length: count }, () => item)

  it('passes a valid rule', () => {
    const errors = validateRule(rule())
    expect(ruleIsValid(errors)).toBe(true)
    expect(errors).toEqual({ conditions: [undefined], actions: [undefined] })
  })

  it('takes 1 to 10 conditions', () => {
    expect(validateRule(rule({ conditions: [] })).conditionList).toBe('settings.filters.error.noConditions')
    expect(validateRule(rule({ conditions: repeat(condition, 10) })).conditionList).toBeUndefined()
    const eleven = validateRule(rule({ conditions: repeat(condition, 11) }))
    expect(eleven.conditionList).toBe('settings.filters.error.tooManyConditions')
    expect(ruleIsValid(eleven)).toBe(false)
  })

  it('takes 1 to 6 actions', () => {
    expect(validateRule(rule({ actions: [] })).actionList).toBe('settings.filters.error.noActions')
    expect(validateRule(rule({ actions: repeat<Action>({ type: 'read' }, 6) })).actionList).toBeUndefined()
    expect(validateRule(rule({ actions: repeat<Action>({ type: 'read' }, 7) })).actionList).toBe(
      'settings.filters.error.tooManyActions',
    )
  })

  it('needs a value that is not only spaces', () => {
    const errors = validateRule(rule({ conditions: [condition, { ...condition, value: '   ' }] }))
    expect(errors.conditions).toEqual([undefined, 'settings.filters.error.valueRequired'])
  })

  it('counts a value of up to 500 characters, an emoji as one', () => {
    const at = (value: string) => validateRule(rule({ conditions: [{ ...condition, value }] })).conditions[0]
    expect(at('a'.repeat(500))).toBeUndefined()
    expect(at('a'.repeat(501))).toBe('settings.filters.error.valueTooLong')
    // 500 emoji are 1000 UTF-16 units, still 500 characters.
    expect(at('😀'.repeat(500))).toBeUndefined()
    expect(at('😀'.repeat(501))).toBe('settings.filters.error.valueTooLong')
  })

  it.each([
    ['a line break', 'a\nb'],
    ['a tab', 'a\tb'],
    ['a NUL', 'a\u0000b'],
    ['DEL', 'a\u007fb'],
    ['a C1 control', 'a\u0085b'],
  ])('refuses a value with %s', (_name, value) => {
    expect(validateRule(rule({ conditions: [{ ...condition, value }] })).conditions[0]).toBe(
      'settings.filters.error.valueCharacters',
    )
  })

  it('takes a name of up to 100 characters, an emoji as one', () => {
    expect(validateRule(rule({ name: 'a'.repeat(100) })).name).toBeUndefined()
    expect(validateRule(rule({ name: '😀'.repeat(100) })).name).toBeUndefined()
    expect(validateRule(rule({ name: 'a'.repeat(101) })).name).toBe('settings.filters.error.nameTooLong')
  })

  it('takes one move or delete', () => {
    const errors = validateRule(rule({ actions: [{ type: 'move', folder: 'News' }, { type: 'delete' }] }))
    expect(errors.actions).toEqual([undefined, 'settings.filters.error.oneMove'])
    expect(validateRule(rule({ actions: [{ type: 'delete' }, { type: 'delete' }] })).actions[1]).toBe(
      'settings.filters.error.oneMove',
    )
  })

  it('needs a folder to move to', () => {
    expect(validateRule(rule({ actions: [{ type: 'move', folder: '' }] })).actions[0]).toBe(
      'settings.filters.error.folderRequired',
    )
  })

  it('takes stop only last', () => {
    expect(validateRule(rule({ actions: [{ type: 'read' }, { type: 'stop' }] })).actions).toEqual([undefined, undefined])
    expect(validateRule(rule({ actions: [{ type: 'stop' }, { type: 'read' }] })).actions).toEqual([
      'settings.filters.error.stopLast',
      undefined,
    ])
  })

  it.each([
    ['bob@example.org', undefined],
    ['  bob@example.org  ', undefined],
    ['', 'settings.filters.error.address'],
    ['bob', 'settings.filters.error.address'],
    ['bob@example', 'settings.filters.error.address'],
    ['bob@example.org, alice@example.org', 'settings.filters.error.address'],
    ['Bob <bob@example.org>', 'settings.filters.error.address'],
    ['bob@@example.org', 'settings.filters.error.address'],
  ])('checks the forward address %j', (address, error) => {
    expect(validateRule(rule({ actions: [{ type: 'forward', address }] })).actions[0]).toBe(error)
  })

  it('refuses read and flag when the server lacks imap4flags', () => {
    const lacking = { mailbox: true, imap4flags: false, copy: true }
    const errors = validateRule(rule({ actions: [{ type: 'read' }, { type: 'flag' }, { type: 'stop' }] }), lacking)
    expect(errors.actions).toEqual(['settings.filters.unavailableAction', 'settings.filters.unavailableAction', undefined])
    // Unknown extensions, or ones that include imap4flags, allow them.
    expect(validateRule(rule({ actions: [{ type: 'flag' }] }), null).actions[0]).toBeUndefined()
    expect(validateRule(rule({ actions: [{ type: 'flag' }] }), { ...lacking, imap4flags: true }).actions[0]).toBeUndefined()
  })
})

describe('trimRule', () => {
  it('trims the name, values and forward addresses, and nothing else', () => {
    const trimmed = trimRule(
      rule({
        name: ' News ',
        conditions: [{ field: 'from', op: 'is', value: ' a@example.com ' }],
        actions: [{ type: 'move', folder: ' News ' }, { type: 'forward', address: ' bob@example.org ' }],
      }),
    )
    expect(trimmed.name).toBe('News')
    expect(trimmed.conditions[0].value).toBe('a@example.com')
    expect(trimmed.actions).toEqual([
      { type: 'move', folder: ' News ' },
      { type: 'forward', address: 'bob@example.org' },
    ])
  })
})
