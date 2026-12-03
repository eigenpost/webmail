/** Who may sign in: the domains allowed, starting with the administrator's own, and any already blocked. */
import { useId, useState } from 'react'
import { ApiError, getSettings, putSetting } from '@imapio/api'
import type { AccessLists } from '@imapio/api/types'
import { Button } from '@imapio/ui/components/button'
import { Notice } from '@imapio/ui/components/notice'
import { UnavailableIf } from '@imapio/ui/components/unavailable'
import { EntryField, EntryList } from '@/sections/access-rows'
import { matchEntry, noneFor } from '@/access-entries'
import { entryChoices } from '@/access-rules'
import { domainOf } from '@/patterns'
import { SetupActions, SetupShell } from '@/setup/setup-shell'
import { StepLoadError, StepSkeleton } from '@/setup/setup-load'
import { setupErrorText } from '@/setup/setup-errors'
import { useAdminLoad } from '@/use-admin'
import { useT } from '@/i18n'

export function SignInStep({ address, onDone }: { address: string | null; onDone: () => void }) {
  const t = useT()
  const settings = useAdminLoad(getSettings)
  const data = settings.data

  return (
    <SetupShell screen="signin" title={t('admin.setup.signin.title')}>
      {settings.error !== null ? (
        <StepLoadError error={settings.error} onRetry={settings.reload} />
      ) : data === null || address === null ? (
        <StepSkeleton />
      ) : (
        <SignInForm current={data.signIn.value} domain={domainOf(address)} onDone={onDone} />
      )}
    </SetupShell>
  )
}

function SignInForm({ current, domain, onDone }: { current: AccessLists; domain: string; onDone: () => void }) {
  const t = useT()
  const [allow, setAllow] = useState<string[]>(() => [...new Set([domain, ...current.allow].filter(Boolean))])
  const [block, setBlock] = useState<string[]>(() => current.block)
  const [error, setError] = useState<string | null>(null)
  // A refused allow list shows on the list itself, until it changes.
  const [allowError, setAllowError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)

  async function save() {
    setBusy(true)
    setError(null)
    setAllowError(null)
    try {
      await putSetting('signIn', { allow, block })
      onDone()
    } catch (err) {
      if (err instanceof ApiError && err.status === 400 && err.field === 'allow') setAllowError(setupErrorText(err, 'admin.setup.signin.needOne'))
      else setError(setupErrorText(err, 'admin.settings.saveFailed'))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="flex flex-col gap-4">
      {error !== null && <Notice tone="danger">{error}</Notice>}
      <ListPanel
        title={t('admin.settings.allow')}
        list={allow}
        disabled={busy}
        error={allowError}
        onChange={(next) => {
          setAllow(next)
          setAllowError(null)
        }}
      />
      <ListPanel title={t('admin.settings.block')} list={block} disabled={busy} error={null} onChange={setBlock} />
      <SetupActions>
        <UnavailableIf reason={allow.length === 0 ? t('admin.setup.signin.needOne') : undefined}>
          <Button type="button" disabled={busy} onClick={() => void save()}>
            {busy ? t('admin.saving') : t('admin.setup.continue')}
          </Button>
        </UnavailableIf>
      </SetupActions>
    </div>
  )
}

/** One of the step's lists, the same panel as Access and the Blocklist: typing offers what could be added. */
function ListPanel({
  title,
  list,
  disabled,
  error,
  onChange,
}: {
  title: string
  list: string[]
  disabled: boolean
  error: string | null
  onChange: (next: string[]) => void
}) {
  const t = useT()
  const id = useId()
  const [draft, setDraft] = useState('')
  return (
    <div className="flex flex-col gap-2">
      <h2 id={`${id}-title`} className="text-sm font-semibold">
        {title}
      </h2>
      <EntryList
        title={title}
        labelledBy={`${id}-title`}
        entries={list.map((match) => matchEntry(match, t))}
        empty={t('admin.access.list.empty')}
        disabled={disabled}
        onRemove={(match) => onChange(list.filter((entry) => entry !== match))}
        field={
          <EntryField
            label={t('admin.access.addTo', { list: title })}
            placeholder={t('admin.access.entryPlaceholder')}
            value={draft}
            choices={entryChoices(draft, list).map((match) => matchEntry(match, t))}
            none={noneFor(draft, list, [], t)}
            disabled={disabled}
            describedBy={error === null ? undefined : `${id}-error`}
            onChange={setDraft}
            onPick={(match) => onChange([...list, match])}
          />
        }
      />
      {error !== null && (
        <p id={`${id}-error`} role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}
    </div>
  )
}
