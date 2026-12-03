/**
 * The admin app's Blocklist page: addresses, domains and services that can neither sign in nor be added, whatever
 * Access or a domain's own page says. One list and one Save; the rules and the domains' lists go back unchanged. An
 * entry that would sign the administrator out says so and holds Save.
 */
import { useId, useState } from 'react'
import { getSettings } from '@imapio/api'
import type { AccessRule, AccessSetting, Setting } from '@imapio/api/types'
import { Skeleton } from '@imapio/ui/components/skeleton'
import { AdminLoadError, Page, PageHeader } from '@/sections/admin-shared'
import { SaveButton, SettingCard } from '@/sections/settings-card'
import { same, useSettingSave } from '@/sections/settings-save'
import { EntryField, EntryList, EntryName, LeaveGuard, ServiceDetail, type EntryProblem, type ListEntry } from '@/sections/access-rows'
import { SERVICE_NAME, decide, serviceOfMatch, typedMatch } from '@/access-rules'
import { isPattern } from '@/patterns'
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
  const [problem, setProblem] = useState<EntryProblem>(null)
  const { save, busy, error, field, code, clearError } = useSettingSave('access', title, (next) => {
    setList(next.value.blocklist ?? [])
    onSaved(next)
  })
  const dirty = !same(list, stored)

  // The entry that covers the administrator, by the same reading as the rules: the blocklist as rules refusing both.
  const address = useAdministratorAddress(null)
  const asRules: AccessRule[] = [...list.map((match) => ({ match, signIn: false, addAccount: false })), { match: '*', signIn: true, addAccount: true }]
  const decided = address !== null && address !== '' ? decide(asRules, address, 'signIn', []) : null
  const lockedMatch = decided !== null && !decided.allowed ? (list[decided.index] ?? null) : null
  // The server's own check names the entry by its place in what was sent, which is still what is shown.
  const serverIndex = error !== null && code === 'signin_locks_you_out' ? /^blocklist\[(\d+)\]$/.exec(field ?? '')?.[1] : undefined
  const serverMatch = serverIndex === undefined ? null : (list[Number(serverIndex)] ?? null)
  const locked = lockedMatch ?? serverMatch

  let reason: string | undefined
  if (draft.trim() !== '') reason = t('admin.access.entryPending')
  else if (lockedMatch !== null) reason = t('admin.settings.locksYouOut')

  function change(next: string[]) {
    setList(next)
    if (serverMatch !== null) clearError()
  }

  function add() {
    if (draft.trim() === '') {
      setProblem(null)
      return
    }
    const match = typedMatch(draft)
    if (serviceOfMatch(match) === null && !isPattern(match)) {
      setProblem('invalid')
      return
    }
    if (list.includes(match)) {
      setProblem('duplicate')
      return
    }
    change([...list, match])
    setDraft('')
    setProblem(null)
  }

  const entries: ListEntry[] = list.map((match) => {
    const service = serviceOfMatch(match)
    return {
      key: match,
      label: service === null ? match : SERVICE_NAME[service],
      name: service === null ? <EntryName match={match} /> : SERVICE_NAME[service],
      detail: service === null ? undefined : <ServiceDetail service={service} />,
      problem: locked === match ? t('admin.access.locksYouOut', { address: address ?? '' }) : undefined,
    }
  })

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
        <EntryList
          title={t('admin.blocklist.entries')}
          titleHidden
          entries={entries}
          disabled={busy}
          onRemove={(match) => change(list.filter((entry) => entry !== match))}
          field={
            <EntryField
              label={t('admin.access.addTo', { list: t('admin.blocklist.entries') })}
              placeholder={t('admin.access.entryPlaceholder')}
              addLabel={entries.length === 0 ? t('admin.access.list.addOne') : undefined}
              value={draft}
              problem={problem === null ? null : t(problem === 'invalid' ? 'admin.access.invalidEntry' : 'admin.access.duplicate')}
              disabled={busy}
              onChange={(value) => {
                setDraft(value)
                setProblem(null)
              }}
              onAdd={add}
            />
          }
        />
      </SettingCard>
    </form>
  )
}
