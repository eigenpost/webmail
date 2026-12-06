/**
 * Settings → Filters for one account: Eigenpost's rules, in the order the server applies them,
 * and below them any filter scripts other apps wrote. The rules are edited in a form; the
 * other scripts can only be read, made active or deleted, because they're another app's.
 *
 * An account whose server has no filters, or can't run them, says so instead of a list.
 */
import { useContext, useEffect, useId, useRef, useState, type DragEvent } from 'react'
import {
  ArrowDownIcon,
  ArrowUpIcon,
  EllipsisIcon,
  GripVerticalIcon,
  PencilIcon,
  PlusIcon,
  Trash2Icon,
} from 'lucide-react'
import { ActionMenu, type MenuAction } from '@/components/action-menu'
import { FilterScriptViewer } from '@/components/filter-editor'
import { FilterRuleDialog } from '@/components/filter-rule-dialog'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@eigenpost/ui/components/alert-dialog'
import { Button } from '@eigenpost/ui/components/button'
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@eigenpost/ui/components/dialog'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@eigenpost/ui/components/dropdown-menu'
import { Notice } from '@eigenpost/ui/components/notice'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { Switch } from '@eigenpost/ui/components/switch'
import { needingServer, useOfflineReason } from '@/context/connection-context'
import { NotifyContext } from '@eigenpost/ui/lib/notify'
import { useAutoReply } from '@/hooks/use-auto-reply'
import { useFilters } from '@/hooks/use-filters'
import { useFolders } from '@/hooks/use-folders'
import { useSieveScripts } from '@/hooks/use-sieve-scripts'
import { useT } from '@/i18n'
import type { Folder, Rule, ScriptSummary } from '@eigenpost/api/types'
import { whileDragging } from '@/lib/drag-cancel'
import { carries, dragsWith } from '@/lib/drag'
import { actionUnavailable, filterFolderLabel, MAX_RULES, ruleSentence } from '@/lib/filter-rules'
import { cn } from '@eigenpost/ui/lib/utils'

/** A private type, so other drop zones and apps ignore a rule's drag. */
export const RULE_DRAG_TYPE = 'application/x-imapio-filter-rule' // Stored name, kept from before the rename.

/** The script Eigenpost keeps its rules in, for a server answer that doesn't mark it. */
export const OWN_SCRIPT = 'imapio' // Stored name, kept from before the rename.

function isEigenpostScript(script: ScriptSummary): boolean {
  return script.imapio ?? script.name === OWN_SCRIPT
}

/** `rules` with the one at `from` moved to `to`, an index in the list without it. */
function moved(rules: Rule[], from: number, to: number): Rule[] {
  const next = rules.filter((_, i) => i !== from)
  next.splice(to, 0, rules[from])
  return next
}

/** Whether a move rule names a folder the account no longer has. */
function folderMissing(rule: Rule, folders: Folder[] | null): boolean {
  if (folders === null) return false
  return rule.actions.some(
    (action) => action.type === 'move' && !folders.some((folder) => folder.name === action.folder),
  )
}

export interface FiltersPanelProps {
  accountId: string
}

export function FiltersPanel({ accountId }: FiltersPanelProps) {
  const t = useT()
  const notify = useContext(NotifyContext)
  const offlineReason = useOfflineReason()
  const filters = useFilters(accountId)
  const scripts = useSieveScripts(accountId)
  const { data: folders } = useFolders(accountId)
  // The auto-reply lives in the active script, hidden from its text: the badge says why a
  // script that looks empty is there.
  const { data: autoReply } = useAutoReply(accountId)
  const autoReplyOn = autoReply?.available === true && autoReply.on && !autoReply.ended

  const [editing, setEditing] = useState<{ rule?: Rule } | null>(null)
  const [deletingRule, setDeletingRule] = useState<Rule | null>(null)
  const [deletingScript, setDeletingScript] = useState<string | null>(null)
  const [viewing, setViewing] = useState<string | null>(null)
  const [activating, setActivating] = useState(false)

  const rules = filters.data?.rules ?? []
  const otherScripts = scripts.scripts.filter((script) => !isEigenpostScript(script))
  const folderName = (name: string) => filterFolderLabel(name, folders)
  const atRuleLimit = rules.length >= MAX_RULES

  function reportError(err: unknown) {
    console.warn('Filter action failed', err)
    notify?.({ tone: 'danger', text: err instanceof Error && err.message ? err.message : t('settings.shared.somethingWrong') })
  }

  /** Saves a change made in the list; a refusal puts the list back and says why. */
  async function saveRules(next: Rule[]) {
    const wasActive = filters.data?.active ?? true
    try {
      await filters.save(next)
      // The first save makes Eigenpost's script active when nothing else is.
      if (!wasActive) void scripts.refresh()
    } catch (err) {
      reportError(err)
    }
  }

  /** The form's save: its errors stay in the form, so they're thrown on. */
  async function saveFromForm(rule: Rule) {
    const wasActive = filters.data?.active ?? true
    const exists = rules.some((candidate) => candidate.id === rule.id)
    await filters.save(exists ? rules.map((candidate) => (candidate.id === rule.id ? rule : candidate)) : [...rules, rule])
    if (!wasActive) void scripts.refresh()
  }

  async function runEigenpostFilters() {
    setActivating(true)
    try {
      await filters.activate()
      await scripts.refresh()
    } catch (err) {
      reportError(err)
    } finally {
      setActivating(false)
    }
  }

  async function runOnScript(operation: () => Promise<void>) {
    try {
      await operation()
      // Which script is active decides whether Eigenpost's rules run.
      filters.refetch()
    } catch (err) {
      reportError(err)
    }
  }

  return (
    <div className="flex max-w-2xl flex-col gap-6">
      {filters.status === 'loading' && (
        <div className="flex flex-col gap-1.5" role="status">
          <span className="sr-only">{t('settings.filters.loading')}</span>
          {Array.from({ length: 4 }).map((_, i) => (
            <Skeleton key={i} className="h-11 rounded-lg" />
          ))}
        </div>
      )}

      {(filters.status === 'not-configured' || filters.status === 'unsupported') && (
        <p className="text-sm text-muted-foreground">{t('settings.filters.unavailable')}</p>
      )}

      {filters.status === 'error' && (
        <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
          {filters.error?.message || t('settings.filters.loadFailed')}
        </div>
      )}

      {filters.status === 'ready' && filters.data && (
        <>
          <section className="flex flex-col gap-3">
            {filters.data.otherActive !== null && (
              <Notice
                tone="warning"
                action={
                  <UnavailableIf reason={offlineReason}>
                    <Button
                      type="button"
                      size="sm"
                      variant="outline"
                      disabled={activating}
                      focusableWhenDisabled
                      onClick={() => void runEigenpostFilters()}
                    >
                      {t('settings.filters.useEigenpost')}
                    </Button>
                  </UnavailableIf>
                }
              >
                <span className="break-all">{t('settings.filters.notRunning', { name: filters.data.otherActive })}</span>
              </Notice>
            )}

            {rules.length > 0 ? (
              <RuleList
                rules={rules}
                folders={folders}
                folderName={folderName}
                unavailable={(rule) => rule.actions.some((action) => actionUnavailable(action.type, filters.data?.extensions))}
                offlineReason={offlineReason}
                onEdit={(rule) => setEditing({ rule })}
                onDelete={setDeletingRule}
                onChange={(next) => void saveRules(next)}
              />
            ) : (
              <p className="text-sm text-muted-foreground">{t('settings.filters.none')}</p>
            )}

            <div>
              <UnavailableIf reason={offlineReason ?? (atRuleLimit ? t('settings.filters.error.tooManyRules') : undefined)}>
                <Button type="button" variant="outline" onClick={() => setEditing({})}>
                  <PlusIcon data-icon="inline-start" />
                  {t('settings.filters.new')}
                </Button>
              </UnavailableIf>
            </div>
          </section>

          {scripts.status === 'error' && (
            <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
              {scripts.error?.message || t('settings.filters.loadFailed')}
            </div>
          )}

          {otherScripts.length > 0 && (
            <section className="flex flex-col gap-2">
              <h3 className="text-sm font-medium">{t('settings.filters.otherScripts')}</h3>
              <ul className="flex flex-col divide-y rounded-lg border">
                {otherScripts.map((script) => (
                  <ScriptRow
                    key={script.name}
                    script={script}
                    autoReplyOn={autoReplyOn}
                    offlineReason={offlineReason}
                    onView={() => setViewing(script.name)}
                    onActivate={() => void runOnScript(() => scripts.activate(script.name))}
                    onDelete={() => setDeletingScript(script.name)}
                  />
                ))}
              </ul>
            </section>
          )}
        </>
      )}

      <FilterRuleDialog
        accountId={accountId}
        open={editing !== null}
        onOpenChange={(open) => {
          if (!open) setEditing(null)
        }}
        initial={editing?.rule}
        extensions={filters.data?.extensions ?? null}
        onSave={saveFromForm}
      />

      <Dialog
        open={viewing !== null}
        onOpenChange={(open) => {
          if (!open) setViewing(null)
        }}
      >
        <DialogContent className="sm:max-w-2xl">
          <DialogHeader>
            <DialogTitle className="break-all">{viewing}</DialogTitle>
          </DialogHeader>
          {viewing !== null && <FilterScriptViewer accountId={accountId} name={viewing} />}
        </DialogContent>
      </Dialog>

      <ConfirmDelete
        title={
          deletingRule === null
            ? ''
            : deletingRule.name.trim()
              ? t('settings.shared.deleteConfirm', { name: deletingRule.name.trim() })
              : t('settings.filters.deleteRule')
        }
        open={deletingRule !== null}
        onCancel={() => setDeletingRule(null)}
        onConfirm={() => {
          const rule = deletingRule
          setDeletingRule(null)
          if (rule !== null) void saveRules(rules.filter((candidate) => candidate.id !== rule.id))
        }}
      />
      <ConfirmDelete
        title={deletingScript === null ? '' : t('settings.shared.deleteConfirm', { name: deletingScript })}
        open={deletingScript !== null}
        onCancel={() => setDeletingScript(null)}
        onConfirm={() => {
          const name = deletingScript
          setDeletingScript(null)
          if (name !== null) void runOnScript(() => scripts.remove(name))
        }}
      />
    </div>
  )
}

function ConfirmDelete({
  title,
  open,
  onCancel,
  onConfirm,
}: {
  title: string
  open: boolean
  onCancel: () => void
  onConfirm: () => void
}) {
  const t = useT()
  return (
    <AlertDialog
      open={open}
      onOpenChange={(next) => {
        if (!next) onCancel()
      }}
    >
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle className="break-all">{title}</AlertDialogTitle>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>{t('common.cancel')}</AlertDialogCancel>
          <AlertDialogAction variant="destructive" onClick={onConfirm}>
            {t('common.delete')}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}

function RuleList({
  rules,
  folders,
  folderName,
  unavailable,
  offlineReason,
  onEdit,
  onDelete,
  onChange,
}: {
  rules: Rule[]
  folders: Folder[] | null
  folderName: (name: string) => string
  unavailable: (rule: Rule) => boolean
  offlineReason: string | undefined
  onEdit: (rule: Rule) => void
  onDelete: (rule: Rule) => void
  onChange: (rules: Rule[]) => void
}) {
  const t = useT()
  const listId = useId()
  // The rule a drag is over, and whether the dragged one lands before or after it.
  const [over, setOver] = useState<{ id: string; edge: 'before' | 'after' } | null>(null)
  const dragging = useRef<string | null>(null)
  const stopDrag = useRef<(() => void) | null>(null)
  const resetDrag = () => {
    stopDrag.current = null
    dragging.current = null
    setOver(null)
  }
  // A drag still live when the list goes away drops its listeners with it.
  useEffect(() => () => stopDrag.current?.(), [])

  function move(from: number, to: number) {
    if (to < 0 || to >= rules.length || to === from) return
    onChange(moved(rules, from, to))
  }

  function drop(targetId: string, edge: 'before' | 'after') {
    const from = rules.findIndex((rule) => rule.id === dragging.current)
    const target = rules.findIndex((rule) => rule.id === targetId)
    if (from < 0 || target < 0 || from === target) return
    // Where the target sits once the dragged rule is taken out.
    const targetAfterRemoval = target > from ? target - 1 : target
    move(from, edge === 'before' ? targetAfterRemoval : targetAfterRemoval + 1)
  }

  return (
    <ul className="flex flex-col divide-y rounded-lg border">
      {rules.map((rule, index) => {
        const textId = `${listId}-${index}`
        const sentence = ruleSentence(rule, t, folderName)
        const name = rule.name.trim()
        const missing = folderMissing(rule, folders)
        const notOffered = unavailable(rule)
        const overHere = over?.id === rule.id ? over : null
        const first = index === 0
        const last = index === rules.length - 1
        const canDrag = offlineReason === undefined && rules.length > 1
        const menuGroups: MenuAction[][] = [
          [{ id: 'edit', label: t('settings.filters.edit'), icon: <PencilIcon />, run: () => onEdit(rule) }],
          needingServer(
            [
              {
                id: 'up',
                label: t('settings.filters.moveUp'),
                icon: <ArrowUpIcon />,
                disabled: first,
                run: () => move(index, index - 1),
              },
              {
                id: 'down',
                label: t('settings.filters.moveDown'),
                icon: <ArrowDownIcon />,
                disabled: last,
                run: () => move(index, index + 1),
              },
            ],
            offlineReason,
          ),
          needingServer(
            [
              {
                id: 'delete',
                label: t('settings.shared.deleteEllipsis'),
                icon: <Trash2Icon />,
                destructive: true,
                run: () => onDelete(rule),
              },
            ],
            offlineReason,
          ),
        ]
        return (
          <ActionMenu key={rule.id} groups={menuGroups}>
            <li
              className="relative flex min-h-11 items-center gap-2 px-2 py-1.5 text-sm first:rounded-t-lg last:rounded-b-lg hover:bg-muted/40"
              onDragOver={(event: DragEvent) => {
                const dragged = dragging.current
                if (!carries(event, RULE_DRAG_TYPE) || dragged === null || dragged === rule.id) return
                event.preventDefault()
                event.dataTransfer.dropEffect = 'move'
                const box = event.currentTarget.getBoundingClientRect()
                const edge = event.clientY < box.top + box.height / 2 ? 'before' : 'after'
                if (overHere?.edge !== edge) setOver({ id: rule.id, edge })
              }}
              onDragLeave={(event) => {
                if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setOver(null)
              }}
              onDrop={(event) => {
                event.preventDefault()
                const edge = overHere?.edge
                setOver(null)
                if (edge !== undefined) drop(rule.id, edge)
              }}
            >
              {overHere && (
                <span
                  aria-hidden="true"
                  className={cn(
                    'pointer-events-none absolute inset-x-1 z-10 h-0.5 rounded-full bg-primary',
                    overHere.edge === 'before' ? '-top-px' : '-bottom-px',
                  )}
                />
              )}
              {/* Mouse and pen drag by the handle; touch and keys use Up and Down. */}
              <span
                aria-hidden="true"
                draggable={canDrag}
                onPointerDown={(event) => {
                  // Touch keeps its long press; only a mouse or pen starts the drag.
                  event.currentTarget.draggable = canDrag && dragsWith(event.pointerType)
                }}
                onDragStart={(event) => {
                  dragging.current = rule.id
                  // dragend can be swallowed; this gives the drag other ways to end.
                  stopDrag.current = whileDragging(resetDrag, { native: true })
                  event.dataTransfer.effectAllowed = 'move'
                  event.dataTransfer.setData(RULE_DRAG_TYPE, rule.id)
                  const row = event.currentTarget.closest('li')
                  if (row) event.dataTransfer.setDragImage(row, 16, row.offsetHeight / 2)
                }}
                onDragEnd={() => {
                  stopDrag.current?.()
                  resetDrag()
                }}
                className={cn(
                  'flex shrink-0 cursor-grab text-muted-foreground pointer-coarse:hidden active:cursor-grabbing',
                  !canDrag && 'invisible',
                )}
              >
                <GripVerticalIcon className="size-4" />
              </span>

              <button
                type="button"
                id={textId}
                onClick={() => onEdit(rule)}
                className="flex min-w-0 flex-1 flex-col items-start gap-0.5 rounded-md px-1 py-0.5 text-start outline-none focus-visible:ring-2 focus-visible:ring-ring"
              >
                {name && <span className={cn('max-w-full truncate font-medium', !rule.on && 'text-muted-foreground')}>{name}</span>}
                <span className={cn('max-w-full wrap-break-word', (name || !rule.on) && 'text-muted-foreground', name && 'text-xs')}>
                  {sentence}
                </span>
                {(missing || notOffered) && (
                  <span className="text-xs text-destructive">
                    {[missing && t('settings.filters.folderMissing'), notOffered && t('settings.filters.unavailableAction')]
                      .filter(Boolean)
                      .join(' · ')}
                  </span>
                )}
              </button>

              <Switch
                size="sm"
                checked={rule.on}
                disabled={offlineReason !== undefined}
                aria-labelledby={textId}
                onCheckedChange={(on) => onChange(rules.map((candidate) => (candidate.id === rule.id ? { ...candidate, on } : candidate)))}
              />

              <div className="flex shrink-0 items-center">
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-sm"
                  aria-label={t('settings.filters.moveUp')}
                  title={t('settings.filters.moveUp')}
                  disabled={first || offlineReason !== undefined}
                  onClick={() => move(index, index - 1)}
                >
                  <ArrowUpIcon />
                </Button>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-sm"
                  aria-label={t('settings.filters.moveDown')}
                  title={t('settings.filters.moveDown')}
                  disabled={last || offlineReason !== undefined}
                  onClick={() => move(index, index + 1)}
                >
                  <ArrowDownIcon />
                </Button>
                <DropdownMenu>
                  <DropdownMenuTrigger
                    render={
                      <Button
                        type="button"
                        variant="ghost"
                        size="icon-sm"
                        aria-label={t('settings.filters.ruleActions')}
                        title={t('settings.filters.ruleActions')}
                      />
                    }
                  >
                    <EllipsisIcon />
                  </DropdownMenuTrigger>
                  <DropdownMenuContent align="end">
                    <DropdownMenuItem onClick={() => onEdit(rule)}>
                      <PencilIcon />
                      {t('settings.filters.edit')}
                    </DropdownMenuItem>
                    <DropdownMenuSeparator />
                    <DropdownMenuItem variant="destructive" disabled={offlineReason !== undefined} onClick={() => onDelete(rule)}>
                      <Trash2Icon />
                      {t('settings.shared.deleteEllipsis')}
                    </DropdownMenuItem>
                  </DropdownMenuContent>
                </DropdownMenu>
              </div>
            </li>
          </ActionMenu>
        )
      })}
    </ul>
  )
}

function ScriptRow({
  script,
  autoReplyOn,
  offlineReason,
  onView,
  onActivate,
  onDelete,
}: {
  script: ScriptSummary
  autoReplyOn: boolean
  offlineReason: string | undefined
  onView: () => void
  onActivate: () => void
  onDelete: () => void
}) {
  const t = useT()
  const nameId = useId()
  const menuGroups: MenuAction[][] = [
    [{ id: 'view', label: t('settings.filters.view'), run: onView }],
    needingServer(
      [
        { id: 'activate', label: t('settings.filters.makeActive'), disabled: script.active, run: onActivate },
        // The server refuses to delete its active script (RFC 5804).
        { id: 'delete', label: t('settings.shared.deleteEllipsis'), icon: <Trash2Icon />, disabled: script.active, destructive: true, run: onDelete },
      ],
      offlineReason,
    ),
  ]
  return (
    <ActionMenu groups={menuGroups}>
      <li className="grid min-h-11 grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 gap-y-1 px-3 py-1.5 text-sm first:rounded-t-lg last:rounded-b-lg hover:bg-muted/40 sm:flex">
        <span className="flex min-w-0 items-center gap-2 sm:flex-1">
          <span id={nameId} className="min-w-0 truncate" title={script.name}>
            {script.name}
          </span>
          {script.active && (
            <span className="flex shrink-0 gap-1">
              {autoReplyOn && (
                <span className="rounded bg-primary/10 px-1.5 py-0.5 text-xs text-brand-text">{t('settings.filters.badge.autoReply')}</span>
              )}
              <span className="rounded bg-primary/10 px-1.5 py-0.5 text-xs text-brand-text">{t('settings.filters.badge.active')}</span>
            </span>
          )}
        </span>
        <div className="flex shrink-0 items-center gap-1 max-sm:col-span-2 max-sm:justify-end">
          <Button type="button" variant="ghost" size="sm" aria-describedby={nameId} onClick={onView}>
            {t('settings.filters.view')}
          </Button>
          <UnavailableIf reason={script.active ? undefined : offlineReason}>
            <Button type="button" variant="ghost" size="sm" aria-describedby={nameId} disabled={script.active} onClick={onActivate}>
              {t('settings.filters.makeActive')}
            </Button>
          </UnavailableIf>
          <UnavailableIf reason={script.active ? undefined : offlineReason}>
            <Button
              type="button"
              variant="ghost"
              size="sm"
              aria-describedby={nameId}
              disabled={script.active}
              className="hover:text-destructive"
              onClick={onDelete}
            >
              {t('settings.shared.deleteEllipsis')}
            </Button>
          </UnavailableIf>
        </div>
      </li>
    </ActionMenu>
  )
}
