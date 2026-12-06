/**
 * Filter rules on the client: the sentence a rule reads as, a new rule's defaults, a rule made
 * from a message, and the same limits the server checks, so the form can point at a mistake
 * before saving.
 */
import { getLanguage, type Translate, type TranslationKey } from '@/i18n'
import type { Action, ActionType, Condition, ConditionField, ConditionOp, FilterExtensions, Folder, Rule } from '@eigenpost/api/types'
import { folderDisplayName, folderRole } from '@/lib/folder-role'

export const MAX_CONDITIONS = 10
export const MAX_ACTIONS = 6
export const MAX_RULES = 200
export const MAX_NAME = 100
export const MAX_VALUE = 500

export const CONDITION_FIELDS: readonly ConditionField[] = ['from', 'to_cc', 'subject', 'list']
export const CONDITION_OPS: readonly ConditionOp[] = ['contains', 'not_contains', 'is']
export const ACTION_TYPES: readonly ActionType[] = ['move', 'read', 'flag', 'delete', 'forward', 'stop']

export const FIELD_LABELS: Record<ConditionField, TranslationKey> = {
  from: 'settings.filters.field.from',
  to_cc: 'settings.filters.field.toCc',
  subject: 'settings.filters.field.subject',
  list: 'settings.filters.field.list',
}

export const OP_LABELS: Record<ConditionOp, TranslationKey> = {
  contains: 'settings.filters.op.contains',
  not_contains: 'settings.filters.op.notContains',
  is: 'settings.filters.op.is',
}

export const ACTION_LABELS: Record<ActionType, TranslationKey> = {
  move: 'settings.filters.action.move',
  read: 'settings.filters.action.read',
  flag: 'settings.filters.action.flag',
  delete: 'settings.filters.action.delete',
  forward: 'settings.filters.action.forward',
  stop: 'settings.filters.action.stop',
}

/** Joins phrases the way the active language writes a list: "a, b and c", or "a or b". */
function joinList(parts: string[], type: 'conjunction' | 'disjunction'): string {
  return new Intl.ListFormat(getLanguage(), { style: 'long', type }).format(parts)
}

function conditionText(condition: Condition, t: Translate): string {
  return t('settings.filters.sentence.condition', {
    field: t(FIELD_LABELS[condition.field]),
    op: t(OP_LABELS[condition.op]),
    value: condition.value,
  })
}

function actionText(action: Action, t: Translate, folderName: (name: string) => string): string {
  switch (action.type) {
    case 'move':
      return t('settings.filters.sentence.move', { folder: folderName(action.folder) })
    case 'read':
      return t('settings.filters.sentence.read')
    case 'flag':
      return t('settings.filters.sentence.flag')
    case 'delete':
      return t('settings.filters.sentence.delete')
    case 'forward':
      return t('settings.filters.sentence.forward', { address: action.address })
    case 'stop':
      return t('settings.filters.sentence.stop')
  }
}

/** The rule as one sentence: "When From contains “x”, move to News and mark as read". */
export function ruleSentence(rule: Rule, t: Translate, folderName: (name: string) => string): string {
  const conditions = joinList(
    rule.conditions.map((condition) => conditionText(condition, t)),
    rule.match === 'all' ? 'conjunction' : 'disjunction',
  )
  const actions = joinList(
    rule.actions.map((action) => actionText(action, t, folderName)),
    'conjunction',
  )
  return t('settings.filters.sentence.rule', { conditions, actions })
}

/** A folder as the rules show it: a special folder by its name in the active language, any
 * other by its full path, so two folders with the same last segment can be told apart. */
export function filterFolderLabel(name: string, folders: Folder[] | null | undefined): string {
  const folder = folders?.find((candidate) => candidate.name === name)
  const role = folderRole(name, folder?.attributes ?? [])
  return role ? folderDisplayName(name, role) : name
}

/** A fresh id for a rule. Not `crypto.randomUUID`, which a page served over plain http lacks. */
function ruleId(): string {
  const bytes = crypto.getRandomValues(new Uint8Array(6))
  return `r${Array.from(bytes, (byte) => byte.toString(16).padStart(2, '0')).join('')}`
}

/** A new rule: every condition must match, one empty From condition, and no action yet. */
export function newRule(): Rule {
  return {
    id: ruleId(),
    name: '',
    on: true,
    match: 'all',
    conditions: [{ field: 'from', op: 'contains', value: '' }],
    actions: [],
  }
}

/** A new rule for mail from this message's sender. */
export function ruleFromMessage(message: { from: { email: string } }): Rule {
  return { ...newRule(), conditions: [{ field: 'from', op: 'is', value: message.from.email.trim() }] }
}

/** An empty action of the given type, for the form's type select. */
export function emptyAction(type: ActionType): Action {
  switch (type) {
    case 'move':
      return { type, folder: '' }
    case 'forward':
      return { type, address: '' }
    default:
      return { type }
  }
}

/** Actions the server can't do without an extension it lacks. */
export function actionUnavailable(type: ActionType, extensions: FilterExtensions | null | undefined): boolean {
  return (type === 'read' || type === 'flag') && extensions?.imap4flags === false
}

/** One address, as the server accepts it for a forward. */
const ADDRESS = /^[^\s@<>",;()[\]\\]+@[^\s@<>",;()[\]\\]+\.[^\s@<>",;()[\]\\]+$/

// Control characters can't go into a Sieve string safely; the server refuses them too.
const CONTROL = /\p{Cc}/u

/** Characters as the server counts them: a character outside the BMP is one, not two. */
function charCount(text: string): number {
  return Array.from(text).length
}

export interface RuleErrors {
  name?: TranslationKey
  /** One entry per condition, `undefined` where it's fine. */
  conditions: (TranslationKey | undefined)[]
  /** One entry per action, `undefined` where it's fine. */
  actions: (TranslationKey | undefined)[]
  /** About the rule's conditions or actions as a whole. */
  conditionList?: TranslationKey
  actionList?: TranslationKey
}

/** Whether `validateRule` found nothing. */
export function ruleIsValid(errors: RuleErrors): boolean {
  return (
    errors.name === undefined &&
    errors.conditionList === undefined &&
    errors.actionList === undefined &&
    errors.conditions.every((error) => error === undefined) &&
    errors.actions.every((error) => error === undefined)
  )
}

/** The contract's limits, per field, so the form can show each next to its control. */
export function validateRule(rule: Rule, extensions?: FilterExtensions | null): RuleErrors {
  const errors: RuleErrors = { conditions: [], actions: [] }

  if (charCount(rule.name) > MAX_NAME) errors.name = 'settings.filters.error.nameTooLong'

  if (rule.conditions.length === 0) errors.conditionList = 'settings.filters.error.noConditions'
  else if (rule.conditions.length > MAX_CONDITIONS) errors.conditionList = 'settings.filters.error.tooManyConditions'
  errors.conditions = rule.conditions.map((condition) => {
    if (condition.value.trim() === '') return 'settings.filters.error.valueRequired'
    if (charCount(condition.value) > MAX_VALUE) return 'settings.filters.error.valueTooLong'
    if (CONTROL.test(condition.value)) return 'settings.filters.error.valueCharacters'
    return undefined
  })

  if (rule.actions.length === 0) errors.actionList = 'settings.filters.error.noActions'
  else if (rule.actions.length > MAX_ACTIONS) errors.actionList = 'settings.filters.error.tooManyActions'
  let movesOrDeletes = 0
  errors.actions = rule.actions.map((action, index) => {
    if (actionUnavailable(action.type, extensions)) return 'settings.filters.unavailableAction'
    if (action.type === 'move' || action.type === 'delete') {
      movesOrDeletes += 1
      if (movesOrDeletes > 1) return 'settings.filters.error.oneMove'
    }
    if (action.type === 'move' && action.folder === '') return 'settings.filters.error.folderRequired'
    if (action.type === 'forward' && !ADDRESS.test(action.address.trim())) return 'settings.filters.error.address'
    if (action.type === 'stop' && index !== rule.actions.length - 1) return 'settings.filters.error.stopLast'
    return undefined
  })

  return errors
}

/** The rule as it's sent: values and addresses without the spaces typed around them. */
export function trimRule(rule: Rule): Rule {
  return {
    ...rule,
    name: rule.name.trim(),
    conditions: rule.conditions.map((condition) => ({ ...condition, value: condition.value.trim() })),
    actions: rule.actions.map((action) =>
      action.type === 'forward' ? { ...action, address: action.address.trim() } : action,
    ),
  }
}
