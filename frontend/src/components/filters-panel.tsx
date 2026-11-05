/**
 * `FiltersPanel` lists an account's Sieve scripts, with a "New script" affordance and,
 * once a script is selected/created, a `FilterEditor` for its content. It is the body of
 * Settings → Filters (`filter-settings-section.tsx`).
 * `not-configured`/`unsupported`/`error` statuses from `useSieveScripts` are each
 * rendered distinctly in the panel body rather than as a blank list.
 */
import { useEffect, useState } from 'react'
import { Button } from '@/components/ui/button'
import { FilterEditor } from '@/components/filter-editor'
import { Input } from '@/components/ui/input'
import { Skeleton } from '@/components/ui/skeleton'
import { useAutoReply } from '@/hooks/use-auto-reply'
import { useSieveScripts } from '@/hooks/use-sieve-scripts'

export interface FiltersPanelProps {
  accountId: string
}

export function FiltersPanel({ accountId }: FiltersPanelProps) {
  const { scripts, status, error, save, activate, remove } = useSieveScripts(accountId)
  // The auto-reply lives in the active script, hidden from its text (specs/023 R2): the badge
  // says why a script that looks empty is there.
  const { data: autoReply } = useAutoReply(accountId)
  const autoReplyOn = autoReply?.available === true && autoReply.on && !autoReply.ended
  const [selectedName, setSelectedName] = useState<string | null>(null)
  const [isCreatingNew, setIsCreatingNew] = useState(false)
  const [newScriptName, setNewScriptName] = useState('')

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

  const selectedScript = selectedName ? scripts.find((script) => script.name === selectedName) : undefined

  return (
        <div className="flex max-w-lg flex-col gap-4">
          {status === 'loading' && (
            <div className="flex flex-col gap-1.5" role="status">
              <span className="sr-only">Loading filters…</span>
              {Array.from({ length: 4 }).map((_, i) => (
                <Skeleton key={i} className="h-8 rounded-lg" />
              ))}
            </div>
          )}

          {status === 'not-configured' && (
            <p className="text-sm text-muted-foreground">Not available for this account.</p>
          )}

          {status === 'unsupported' && (
            <p className="text-sm text-muted-foreground">Filters not supported</p>
          )}

          {status === 'error' && (
            <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
              {error?.message ?? 'Could not load Sieve scripts.'}
            </div>
          )}

          {status === 'ready' && (
            <>
              <ul className="flex flex-col gap-1">
                {scripts.map((script) => (
                  <li key={script.name}>
                    <button
                      type="button"
                      onClick={() => handleSelect(script.name)}
                      aria-current={selectedName === script.name && !isCreatingNew}
                      className="flex w-full items-center justify-between gap-2 rounded-lg px-2 py-1.5 text-left text-sm hover:bg-muted aria-current:bg-muted"
                    >
                      <span className="min-w-0 truncate">{script.name}</span>
                      {script.active && (
                        <span className="flex shrink-0 gap-1">
                          {autoReplyOn && (
                            <span className="rounded bg-primary/10 px-1.5 py-0.5 text-xs text-primary">auto-reply</span>
                          )}
                          <span className="rounded bg-primary/10 px-1.5 py-0.5 text-xs text-primary">active</span>
                        </span>
                      )}
                    </button>
                  </li>
                ))}
                {scripts.length === 0 && (
                  <li className="text-sm text-muted-foreground">No scripts yet.</li>
                )}
              </ul>

              <div className="flex gap-2">
                <Input
                  aria-label="New script name"
                  placeholder="New script name"
                  value={newScriptName}
                  onChange={(event) => setNewScriptName(event.target.value)}
                />
                <Button type="button" variant="outline" onClick={handleStartCreate} disabled={!newScriptName.trim()}>
                  New script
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
        </div>
  )
}
