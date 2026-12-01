/** Who may sign in: the domains allowed, starting with the administrator's own, and any already blocked. */
import { useState } from 'react'
import { ApiError, getSettings, putSetting } from '@imapio/api'
import type { AccessLists } from '@imapio/api/types'
import { Button } from '@imapio/ui/components/button'
import { Notice } from '@imapio/ui/components/notice'
import { UnavailableIf } from '@imapio/ui/components/unavailable'
import { PatternList } from '@/pattern-list'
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
      <PatternList
        label={t('admin.settings.allow')}
        values={allow}
        onChange={(next) => {
          setAllow(next)
          setAllowError(null)
        }}
        invalidText={t('admin.patterns.invalid')}
        error={allowError ?? undefined}
        disabled={busy}
      />
      <PatternList
        label={t('admin.settings.block')}
        values={block}
        onChange={setBlock}
        emptyText={t('admin.settings.blockEmpty')}
        invalidText={t('admin.patterns.invalid')}
        disabled={busy}
      />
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
