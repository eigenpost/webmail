/**
 * `FiltersPanel` lists an account's Sieve scripts, with a "New filter" affordance and,
 * once a script is selected/created, a `FilterEditor` for its content. It is the body of
 * Settings → Filters (`filter-settings-section.tsx`).
 * `not-configured`/`unsupported`/`error` statuses from `useSieveScripts` are each
 * rendered distinctly in the panel body rather than as a blank list.
 */
import { useContext, useEffect, useState } from 'react'
import { CheckIcon, Trash2Icon } from 'lucide-react'
import { ActionMenu } from '@/components/action-menu'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { Button } from '@/components/ui/button'
import { NotifyContext } from '@/context/notify-context'
import { FilterEditor } from '@/components/filter-editor'
import { Input } from '@/components/ui/input'
import { Skeleton } from '@/components/ui/skeleton'
import { useAutoReply } from '@/hooks/use-auto-reply'
import { useSieveScripts } from '@/hooks/use-sieve-scripts'
import { useT } from '@/i18n'

export interface FiltersPanelProps {
  accountId: string
}

export function FiltersPanel({ accountId }: FiltersPanelProps) {
  const t = useT()
  const { scripts, status, error, save, activate, remove } = useSieveScripts(accountId)
  // The auto-reply lives in the active script, hidden from its text: the badge
  // says why a script that looks empty is there.
  const { data: autoReply } = useAutoReply(accountId)
  const autoReplyOn = autoReply?.available === true && autoReply.on && !autoReply.ended
  const [selectedName, setSelectedName] = useState<string | null>(null)
  const [isCreatingNew, setIsCreatingNew] = useState(false)
  const [newScriptName, setNewScriptName] = useState('')
  const [confirmDelete, setConfirmDelete] = useState<string | null>(null)
  const notify = useContext(NotifyContext)

  // If a previously-selected EXISTING script disappears from the list (e.g. deleted
  // from elsewhere), fall back to no selection rather than showing a stale editor. A
  // not-yet-saved new script is exempt — it never was in `scripts` to begin with.
  useEffect(() => {
    if (
      !isCreatingNew &&
      selectedName !== null &&
      !scripts.some((script) => script.name === selectedName)
    ) {
      setSelectedName(null)
    }
  }, [scripts, selectedName, isCreatingNew])

  function handleSelect(name: string) {
    setIsCreatingNew(false)
    setSelectedName(name)
  }

  function handleStartCreate() {
    const name = newScriptName.trim()
    if (!name) return
    setIsCreatingNew(true)
    setSelectedName(name)
    setNewScriptName('')
  }

  async function handleSave(name: string, content: string) {
    await save(name, content)
    setIsCreatingNew(false)
    setSelectedName(name)
  }

  async function handleDelete(name: string) {
    await remove(name)
    setSelectedName(null)
    setIsCreatingNew(false)
  }

  /** Activate or Delete from a row's menu: failures say so, as the editor's buttons do. */
  async function runFromMenu(operation: () => Promise<void>) {
    try {
      await operation()
    } catch (err) {
      console.warn('Filter action failed', err)
      notify?.({ tone: 'danger', text: err instanceof Error && err.message ? err.message : t('settings.shared.somethingWrong') })
    }
  }

  const selectedScript = selectedName ? scripts.find((script) => script.name === selectedName) : undefined

  return (
        <div className="flex max-w-lg flex-col gap-4">
          {status === 'loading' && (
            <div className="flex flex-col gap-1.5" role="status">
              <span className="sr-only">{t('settings.filters.loading')}</span>
              {Array.from({ length: 4 }).map((_, i) => (
                <Skeleton key={i} className="h-8 rounded-lg" />
              ))}
            </div>
          )}

          {(status === 'not-configured' || status === 'unsupported') && (
            <p className="text-sm text-muted-foreground">{t('settings.filters.unavailable')}</p>
          )}

          {status === 'error' && (
            <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
              {error?.message ?? t('settings.filters.loadFailed')}
            </div>
          )}

          {status === 'ready' && (
            <>
              <ul className="flex flex-col gap-1">
                {scripts.map((script) => (
                  <ActionMenu
                    key={script.name}
                    groups={[
                      [
                        {
                          id: 'activate',
                          label: t('settings.filters.activate'),
                          icon: <CheckIcon />,
                          disabled: script.active,
                          run: () => void runFromMenu(() => activate(script.name)),
                        },
                      ],
                      [
                        {
                          id: 'delete',
                          label: t('settings.shared.deleteEllipsis'),
                          icon: <Trash2Icon />,
                          // The server refuses to delete its active script (RFC 5804).
                          disabled: script.active,
                          destructive: true,
                          run: () => setConfirmDelete(script.name),
                        },
                      ],
                    ]}
                  >
                  <li>
                    <button
                      type="button"
                      onClick={() => handleSelect(script.name)}
                      aria-current={selectedName === script.name && !isCreatingNew}
                      className="flex w-full items-center justify-between gap-2 rounded-lg px-2 py-1.5 text-start text-sm hover:bg-muted aria-current:bg-muted"
                    >
                      <span className="min-w-0 truncate">{script.name}</span>
                      {script.active && (
                        <span className="flex shrink-0 gap-1">
                          {autoReplyOn && (
                            <span className="rounded bg-primary/10 px-1.5 py-0.5 text-xs text-brand-text">{t('settings.filters.badge.autoReply')}</span>
                          )}
                          <span className="rounded bg-primary/10 px-1.5 py-0.5 text-xs text-brand-text">{t('settings.filters.badge.active')}</span>
                        </span>
                      )}
                    </button>
                  </li>
                  </ActionMenu>
                ))}
                {scripts.length === 0 && (
                  <li className="text-sm text-muted-foreground">{t('settings.filters.none')}</li>
                )}
              </ul>

              <div className="flex gap-2">
                <Input
                  aria-label={t('settings.filters.newName')}
                  placeholder={t('settings.filters.newName')}
                  value={newScriptName}
                  onChange={(event) => setNewScriptName(event.target.value)}
                />
                <Button type="button" variant="outline" onClick={handleStartCreate} disabled={!newScriptName.trim()}>
                  {t('settings.filters.new')}
                </Button>
              </div>

              {selectedName && (
                <FilterEditor
                  key={selectedName}
                  accountId={accountId}
                  name={selectedName}
                  isNew={isCreatingNew || selectedScript === undefined}
                  active={selectedScript?.active ?? false}
                  autoReplyOn={autoReplyOn}
                  onSave={handleSave}
                  onActivate={activate}
                  onDelete={handleDelete}
                />
              )}
            </>
          )}
          <AlertDialog
            open={confirmDelete !== null}
            onOpenChange={(open) => {
              if (!open) setConfirmDelete(null)
            }}
          >
            <AlertDialogContent>
              <AlertDialogHeader>
                <AlertDialogTitle className="break-all">
                  {t('settings.shared.deleteConfirm', { name: confirmDelete ?? '' })}
                </AlertDialogTitle>
              </AlertDialogHeader>
              <AlertDialogFooter>
                <AlertDialogCancel>{t('common.cancel')}</AlertDialogCancel>
                <AlertDialogAction
                  variant="destructive"
                  onClick={() => {
                    const name = confirmDelete
                    setConfirmDelete(null)
                    if (name !== null) void runFromMenu(() => handleDelete(name))
                  }}
                >
                  {t('common.delete')}
                </AlertDialogAction>
              </AlertDialogFooter>
            </AlertDialogContent>
          </AlertDialog>
        </div>
  )
}
