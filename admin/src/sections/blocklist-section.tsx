/**
 * The admin app's Blocklist page: addresses, domains and services that can neither sign in nor be added, whatever
 * Access or a domain's own page says. One list and one Save; the rules and the domains' lists go back unchanged. An
 * entry that would sign the administrator out says so and holds Save. A domain's Access page keeps a list of its own
 * with the same pieces.
 */
import { useId, useState } from 'react'
import { getSettings } from '@imapio/api'
import type { AccessSetting, Setting } from '@imapio/api/types'
import { Skeleton } from '@imapio/ui/components/skeleton'
import { AdminLoadError, Page, PageHeader } from '@/sections/admin-shared'
import { SaveButton, SettingCard } from '@/sections/settings-card'
import { same, useSettingSave } from '@/sections/settings-save'
import { EntryField, EntryList, LeaveGuard } from '@/sections/access-rows'
import { matchEntry, noneFor } from '@/access-entries'
import { blockingEntry, entryChoices } from '@/access-rules'
import { useAdministratorAddress } from '@/setup/setup-address'
import { useAdminLoad } from '@/use-admin'
import { useT } from '@/i18n'

export function BlocklistSection() {
  const t = useT()
  const { data, error, reload } = useAdminLoad(getSettings)
  // A save answers the setting as it now stands.
  const [saved, setSaved] = useState<Setting<AccessSetting> | null>(null)
  const access = saved ?? data?.access ?? null

  return (
    <Page width="form">
      <PageHeader title={t('admin.section.blocklist')} />
      {error !== null && <AdminLoadError error={error} fallback="admin.settings.loadFailed" onRetry={reload} />}
      {data === null && error === null && (
        <div role="status">
          <span className="sr-only">{t('admin.loading')}</span>
          <Skeleton className="h-48 w-full rounded-xl" />
        </div>
      )}
      {access !== null && <Blocklist setting={access} onSaved={setSaved} />}
    </Page>
  )
}

function Blocklist({ setting, onSaved }: { setting: Setting<AccessSetting>; onSaved: (setting: Setting<AccessSetting>) => void }) {
  const t = useT()
  const id = useId()
  const title = t('admin.section.blocklist')
  const stored = setting.value.blocklist ?? []
  const [list, setList] = useState<string[]>(stored)
  const [draft, setDraft] = useState('')
  const { save, busy, error, field, code, clearError } = useSettingSave('access', title, (next) => {
    setList(next.value.blocklist ?? [])
    onSaved(next)
  })
  const dirty = !same(list, stored)

  const address = useAdministratorAddress(null)
  const lockedMatch = blockingEntry(list, address)
  // The server's own check names the entry by its place in what was sent, which is still what is shown.
  const serverIndex = error !== null && code === 'signin_locks_you_out' ? /^blocklist\[(\d+)\]$/.exec(field ?? '')?.[1] : undefined
  const serverMatch = serverIndex === undefined ? null : (list[Number(serverIndex)] ?? null)

  let reason: string | undefined
  if (draft.trim() !== '') reason = t('admin.access.entryPending')
  else if (lockedMatch !== null) reason = t('admin.settings.locksYouOut')

  return (
    <form
      noValidate
      onSubmit={(event) => {
        event.preventDefault()
        if (dirty && reason === undefined) void save({ rules: setting.value.rules, domains: setting.value.domains ?? [], blocklist: list })
      }}
    >
      <LeaveGuard dirty={dirty && !busy} />
      <SettingCard id={id} anchor="blocklist" title={title} error={serverMatch === null ? error : null} footer={<SaveButton busy={busy} dirty={dirty} reason={reason} />} bare>
        <p className="max-w-prose text-sm text-muted-foreground">{t('admin.blocklist.lead')}</p>
        <BlockEntries
          list={list}
          onChange={(next) => {
            setList(next)
            if (serverMatch !== null) clearError()
          }}
          draft={draft}
          onDraft={setDraft}
          busy={busy}
          locked={lockedMatch ?? serverMatch}
          address={address}
        />
      </SettingCard>
    </form>
  )
}

/**
 * A blocklist's panel: what's on it, each with what kind of entry it is, and the field offering what typing could block.
 * The Blocklist page and a domain's Access tab show the same one. The entry that would sign the administrator out
 * (`locked`) says so.
 */
export function BlockEntries({
  list,
  onChange,
  draft,
  onDraft,
  busy,
  locked,
  address,
  level = 'h2',
}: {
  list: readonly string[]
  onChange: (next: string[]) => void
  draft: string
  onDraft: (value: string) => void
  busy: boolean
  locked: string | null
  address: string | null
  /** The panel's own heading, read only by screen readers: one below the heading it sits under. */
  level?: 'h2' | 'h3'
}) {
  const t = useT()
  const name = t('admin.blocklist.entries')
  const entries = list.map((match) => ({ ...matchEntry(match, t), problem: locked === match ? t('admin.access.locksYouOut', { address: address ?? '' }) : undefined }))
  return (
    <EntryList
      title={name}
      level={level}
      entries={entries}
      empty={t('admin.blocklist.empty')}
      disabled={busy}
      onRemove={(match) => onChange(list.filter((entry) => entry !== match))}
      field={
        <EntryField
          label={t('admin.access.addTo', { list: name })}
          placeholder={t('admin.access.entryPlaceholder')}
          value={draft}
          choices={entryChoices(draft, list).map((match) => matchEntry(match, t))}
          none={noneFor(draft, list, [], t)}
          disabled={busy}
          onChange={onDraft}
          onPick={(match) => onChange([...list, match])}
        />
      }
    />
  )
}
