/**
 * The form for one filter rule: its name, its conditions and what it does. It holds the rule
 * only while open; `onSave` gets the finished rule and the dialog closes once that resolves.
 *
 * The server's limits are checked here too, so each mistake shows next to its control. They
 * show from the first Save on, then follow the typing, so a half-filled new rule isn't red
 * before the person has had a go at it.
 */
import { useId, useRef, useState, type FormEvent } from 'react'
import { PlusIcon, XIcon } from 'lucide-react'
import { ChoiceGroup } from '@/components/preference-choice-group'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { Button } from '@eigenpost/ui/components/button'
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@eigenpost/ui/components/dialog'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Notice } from '@eigenpost/ui/components/notice'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@eigenpost/ui/components/select'
import { useOfflineReason } from '@/context/connection-context'
import { useFolders } from '@/hooks/use-folders'
import { useT, type TranslationKey } from '@/i18n'
import { ApiError } from '@/lib/api'
import { folderRole } from '@/lib/folder-role'
import type {
  Action,
  ActionType,
  Condition,
  ConditionField,
  ConditionOp,
  FilterExtensions,
  Folder,
  Rule,
} from '@eigenpost/api/types'
import {
  ACTION_LABELS,
  ACTION_TYPES,
  actionUnavailable,
  CONDITION_FIELDS,
  CONDITION_OPS,
  emptyAction,
  FIELD_LABELS,
  filterFolderLabel,
  MAX_ACTIONS,
  MAX_CONDITIONS,
  MAX_NAME,
  newRule,
  OP_LABELS,
  ruleIsValid,
  type RuleErrors,
  trimRule,
  validateRule,
} from '@/lib/filter-rules'

export interface FilterRuleDialogProps {
  accountId: string
  /** The rule to edit or start from; a new rule when absent. */
  initial?: Rule
  /** Titles the form New filter even with `initial`, for a rule filled in from a message. */
  isNew?: boolean
  /** What the account's server offers; `null` while unknown, when every action is offered. */
  extensions: FilterExtensions | null
  onSave: (rule: Rule) => Promise<void>
  open: boolean
  onOpenChange: (open: boolean) => void
}

export function FilterRuleDialog({
  accountId,
  initial,
  isNew = initial === undefined,
  extensions,
  onSave,
  open,
  onOpenChange,
}: FilterRuleDialogProps) {
  const t = useT()
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>{isNew ? t('settings.filters.new') : t('settings.filters.editRule')}</DialogTitle>
        </DialogHeader>
        {/* The popup unmounts once closed, so every opening starts again from `initial`. */}
        <RuleForm
          key={initial?.id ?? 'new'}
          accountId={accountId}
          initial={initial}
          extensions={extensions}
          onSave={onSave}
          onClose={() => onOpenChange(false)}
        />
      </DialogContent>
    </Dialog>
  )
}

/** Folders mail can be filed into: not the ones that only hold other folders, nor Rejects, which
 * only the server files into (it shows as Refused inside Spam). */
function fileableFolders(folders: Folder[] | null): Folder[] {
  return (folders ?? []).filter(
    (folder) =>
      !folder.attributes.some((attr) => /^\\(noselect|nonexistent)$/i.test(attr)) &&
      folderRole(folder.name, folder.attributes) !== 'rejects',
  )
}

function RuleForm({
  accountId,
  initial,
  extensions,
  onSave,
  onClose,
}: {
  accountId: string
  initial: Rule | undefined
  extensions: FilterExtensions | null
  onSave: (rule: Rule) => Promise<void>
  onClose: () => void
}) {
  const t = useT()
  const id = useId()
  const offlineReason = useOfflineReason()
  const { data: folderData } = useFolders(accountId)
  const folders = fileableFolders(folderData)
  const [rule, setRule] = useState<Rule>(() => initial ?? newRule())
  const [showErrors, setShowErrors] = useState(false)
  const [saving, setSaving] = useState(false)
  const [saveError, setSaveError] = useState<string | null>(null)
  const formRef = useRef<HTMLFormElement>(null)

  const errors = validateRule(rule, extensions)
  const shown: RuleErrors = showErrors ? errors : { conditions: [], actions: [] }

  function setConditions(update: (conditions: Condition[]) => Condition[]) {
    setRule((prev) => ({ ...prev, conditions: update(prev.conditions) }))
  }
  function setActions(update: (actions: Action[]) => Action[]) {
    setRule((prev) => ({ ...prev, actions: update(prev.actions) }))
  }

  /** The first type a new action row can take: one the server offers and the rule can still have. */
  function nextActionType(): ActionType {
    return ACTION_TYPES.find((type) => typeBlocked(type, rule.actions, -1) === null) ?? 'forward'
  }

  /** Why `type` can't be chosen for the row at `index`, or `null` when it can. */
  function typeBlocked(type: ActionType, actions: Action[], index: number): 'server' | 'used' | null {
    if (actionUnavailable(type, extensions)) return 'server'
    const others = actions.filter((_, i) => i !== index)
    if ((type === 'move' || type === 'delete') && others.some((a) => a.type === 'move' || a.type === 'delete')) {
      return 'used'
    }
    if ((type === 'read' || type === 'flag' || type === 'stop') && others.some((a) => a.type === type)) return 'used'
    return null
  }

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (saving || offlineReason !== undefined) return
    setShowErrors(true)
    setSaveError(null)
    if (!ruleIsValid(errors)) {
      // Point at the first mistake once the errors have rendered.
      requestAnimationFrame(() => {
        formRef.current?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus()
      })
      return
    }
    setSaving(true)
    try {
      await onSave(trimRule(rule))
      onClose()
    } catch (err) {
      setSaveError(err instanceof ApiError && err.message ? err.message : t('settings.filters.notSaved'))
    } finally {
      setSaving(false)
    }
  }

  const formId = `${id}-form`
  const atConditionLimit = rule.conditions.length >= MAX_CONDITIONS
  const atActionLimit = rule.actions.length >= MAX_ACTIONS

  return (
    <>
      <form
        id={formId}
        ref={formRef}
        noValidate
        onSubmit={(event) => void handleSubmit(event)}
        className="-mx-4 flex max-h-[65vh] flex-col gap-5 overflow-y-auto px-4 py-1"
      >
        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${id}-name`}>{t('settings.filters.name')}</Label>
          <Input
            id={`${id}-name`}
            value={rule.name}
            maxLength={MAX_NAME}
            autoComplete="off"
            aria-invalid={shown.name !== undefined}
            aria-describedby={shown.name ? `${id}-name-error` : undefined}
            onChange={(event) => setRule((prev) => ({ ...prev, name: event.target.value }))}
          />
          {shown.name && <FieldError id={`${id}-name-error`} text={t(shown.name)} />}
        </div>

        <fieldset className="flex min-w-0 flex-col gap-2">
          <legend className="mb-2 text-sm font-medium">{t('settings.filters.conditions')}</legend>
          {rule.conditions.length > 1 && (
            <div className="mb-1">
              <ChoiceGroup
                label={t('settings.filters.match.label')}
                choices={[
                  { value: 'all' as const, label: t('settings.filters.match.all') },
                  { value: 'any' as const, label: t('settings.filters.match.any') },
                ]}
                value={rule.match}
                onChange={(match) => setRule((prev) => ({ ...prev, match }))}
              />
            </div>
          )}
          {rule.conditions.map((condition, index) => (
            <ConditionRow
              key={index}
              id={`${id}-c${index}`}
              condition={condition}
              error={shown.conditions[index] && t(shown.conditions[index])}
              canRemove={rule.conditions.length > 1}
              onChange={(next) => setConditions((list) => list.map((c, i) => (i === index ? next : c)))}
              onRemove={() => setConditions((list) => list.filter((_, i) => i !== index))}
            />
          ))}
          {shown.conditionList && <FieldError text={t(shown.conditionList)} />}
          <div>
            <UnavailableIf reason={atConditionLimit ? t('settings.filters.error.tooManyConditions') : undefined}>
              <Button
                type="button"
                variant="ghost"
                size="sm"
                className="-ms-2.5"
                onClick={() => setConditions((list) => [...list, { field: 'from', op: 'contains', value: '' }])}
              >
                <PlusIcon data-icon="inline-start" />
                {t('settings.filters.addCondition')}
              </Button>
            </UnavailableIf>
          </div>
        </fieldset>

        <fieldset className="flex min-w-0 flex-col gap-2">
          <legend className="mb-2 text-sm font-medium">{t('settings.filters.actions')}</legend>
          {rule.actions.map((action, index) => (
            <ActionRow
              key={index}
              id={`${id}-a${index}`}
              action={action}
              error={shown.actions[index]}
              folders={folders}
              folderData={folderData}
              blocked={(type) => typeBlocked(type, rule.actions, index)}
              onChange={(next) => setActions((list) => list.map((a, i) => (i === index ? next : a)))}
              onRemove={() => setActions((list) => list.filter((_, i) => i !== index))}
            />
          ))}
          {shown.actionList && <FieldError text={t(shown.actionList)} />}
          <div>
            <UnavailableIf reason={atActionLimit ? t('settings.filters.error.tooManyActions') : undefined}>
              <Button
                type="button"
                variant="ghost"
                size="sm"
                className="-ms-2.5"
                onClick={() => setActions((list) => [...list, emptyAction(nextActionType())])}
              >
                <PlusIcon data-icon="inline-start" />
                {t('settings.filters.addAction')}
              </Button>
            </UnavailableIf>
          </div>
        </fieldset>
      </form>

      {saveError && <Notice tone="danger">{saveError}</Notice>}

      <DialogFooter>
        <Button type="button" variant="outline" onClick={onClose}>
          {t('common.cancel')}
        </Button>
        <UnavailableIf reason={offlineReason}>
          <Button type="submit" form={formId} disabled={saving} focusableWhenDisabled>
            {saving ? t('settings.shared.saving') : t('common.save')}
          </Button>
        </UnavailableIf>
      </DialogFooter>
    </>
  )
}

function FieldError({ id, text }: { id?: string; text: string }) {
  return (
    <p id={id} className="text-xs text-destructive">
      {text}
    </p>
  )
}

function ConditionRow({
  id,
  condition,
  error,
  canRemove,
  onChange,
  onRemove,
}: {
  id: string
  condition: Condition
  error: string | undefined
  canRemove: boolean
  onChange: (next: Condition) => void
  onRemove: () => void
}) {
  const t = useT()
  const errorId = `${id}-error`
  return (
    <div className="flex flex-col gap-1">
      {/* Narrow: field and comparison side by side, the value under them. Wide: one row. */}
      <div className="grid grid-cols-[minmax(0,1fr)_minmax(0,1fr)_auto] gap-2 sm:grid-cols-[10rem_9rem_minmax(0,1fr)_auto]">
        <Select
          value={condition.field}
          onValueChange={(next: ConditionField | null) => {
            if (next) onChange({ ...condition, field: next })
          }}
        >
          <SelectTrigger className="w-full" aria-label={t('settings.filters.fieldLabel')}>
            <SelectValue>{(value: ConditionField) => t(FIELD_LABELS[value])}</SelectValue>
          </SelectTrigger>
          <SelectContent>
            {CONDITION_FIELDS.map((field) => (
              <SelectItem key={field} value={field}>
                {t(FIELD_LABELS[field])}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <Select
          value={condition.op}
          onValueChange={(next: ConditionOp | null) => {
            if (next) onChange({ ...condition, op: next })
          }}
        >
          <SelectTrigger className="w-full" aria-label={t('settings.filters.opLabel')}>
            <SelectValue>{(value: ConditionOp) => t(OP_LABELS[value])}</SelectValue>
          </SelectTrigger>
          <SelectContent>
            {CONDITION_OPS.map((op) => (
              <SelectItem key={op} value={op}>
                {t(OP_LABELS[op])}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <Input
          className="order-last col-span-2 sm:order-none sm:col-span-1"
          value={condition.value}
          aria-label={t('settings.filters.valueLabel')}
          aria-invalid={error !== undefined}
          aria-describedby={error ? errorId : undefined}
          autoComplete="off"
          spellCheck={false}
          onChange={(event) => onChange({ ...condition, value: event.target.value })}
        />
        <RemoveButton label={t('settings.filters.removeCondition')} disabled={!canRemove} onClick={onRemove} />
      </div>
      {error && <FieldError id={errorId} text={error} />}
    </div>
  )
}

function ActionRow({
  id,
  action,
  error,
  folders,
  folderData,
  blocked,
  onChange,
  onRemove,
}: {
  id: string
  action: Action
  error: TranslationKey | undefined
  folders: Folder[]
  folderData: Folder[] | null
  blocked: (type: ActionType) => 'server' | 'used' | null
  onChange: (next: Action) => void
  onRemove: () => void
}) {
  const t = useT()
  const errorId = `${id}-error`
  const missingFolder =
    action.type === 'move' &&
    action.folder !== '' &&
    folderData !== null &&
    !folders.some((folder) => folder.name === action.folder)
  const unavailableReason = t('settings.filters.unavailableAction')
  const describedBy = error || missingFolder ? errorId : undefined
  const errorText = error ? t(error) : missingFolder ? t('settings.filters.folderMissing') : undefined
  // The folder or address is what's wrong for these; the type for everything else.
  const paramError = error === 'settings.filters.error.folderRequired' || error === 'settings.filters.error.address'

  return (
    <div className="flex flex-col gap-1">
      <div className="grid grid-cols-[minmax(0,1fr)_auto] gap-2 sm:grid-cols-[14rem_minmax(0,1fr)_auto]">
        <Select
          value={action.type}
          onValueChange={(next: ActionType | null) => {
            if (next && next !== action.type) onChange(emptyAction(next))
          }}
        >
          <SelectTrigger
            className="w-full"
            aria-label={t('settings.filters.actionLabel')}
            aria-invalid={error !== undefined && !paramError}
            aria-describedby={describedBy}
          >
            <SelectValue>{(value: ActionType) => t(ACTION_LABELS[value])}</SelectValue>
          </SelectTrigger>
          <SelectContent>
            {ACTION_TYPES.map((type) => {
              const why = blocked(type)
              return (
                <SelectItem
                  key={type}
                  value={type}
                  disabled={why !== null && type !== action.type}
                  aria-description={why === 'server' ? unavailableReason : undefined}
                  className={why === 'server' ? 'items-start' : undefined}
                >
                  {why === 'server' ? (
                    <span className="flex min-w-0 flex-col">
                      <span>{t(ACTION_LABELS[type])}</span>
                      <span className="text-xs whitespace-normal text-muted-foreground">{unavailableReason}</span>
                    </span>
                  ) : (
                    t(ACTION_LABELS[type])
                  )}
                </SelectItem>
              )
            })}
          </SelectContent>
        </Select>

        {action.type === 'move' && (
          <Select
            value={action.folder === '' ? null : action.folder}
            onValueChange={(next: string | null) => {
              if (next) onChange({ type: 'move', folder: next })
            }}
          >
            <SelectTrigger
              className="order-last col-span-2 w-full sm:order-none sm:col-span-1"
              aria-label={t('settings.filters.folderLabel')}
              aria-invalid={paramError || missingFolder}
              aria-describedby={describedBy}
            >
              <SelectValue placeholder={t('settings.filters.folderLabel')}>
                {(value: string | null) => (value ? filterFolderLabel(value, folderData) : null)}
              </SelectValue>
            </SelectTrigger>
            <SelectContent>
              {missingFolder && (
                <SelectItem value={action.folder} disabled>
                  <span className="truncate">{action.folder}</span>
                </SelectItem>
              )}
              {folders.map((folder) => (
                <SelectItem key={folder.name} value={folder.name}>
                  <span className="truncate">{filterFolderLabel(folder.name, folderData)}</span>
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        )}

        {action.type === 'forward' && (
          <Input
            className="order-last col-span-2 sm:order-none sm:col-span-1"
            type="email"
            inputMode="email"
            value={action.address}
            aria-label={t('settings.filters.addressLabel')}
            aria-invalid={paramError}
            aria-describedby={describedBy}
            autoComplete="off"
            spellCheck={false}
            dir="ltr"
            onChange={(event) => onChange({ type: 'forward', address: event.target.value })}
          />
        )}

        {action.type !== 'move' && action.type !== 'forward' && <span className="hidden sm:block" aria-hidden />}

        <RemoveButton label={t('settings.filters.removeAction')} onClick={onRemove} />
      </div>
      {errorText && <FieldError id={errorId} text={errorText} />}
    </div>
  )
}

function RemoveButton({ label, disabled = false, onClick }: { label: string; disabled?: boolean; onClick: () => void }) {
  return (
    <Button
      type="button"
      variant="ghost"
      size="icon"
      aria-label={label}
      title={label}
      disabled={disabled}
      onClick={onClick}
    >
      <XIcon />
    </Button>
  )
}
