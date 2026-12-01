/** Who may sign in: the domains, starting with the administrator's own. */
import { useState } from 'react'
import { getSettings, putSetting } from '@imapio/api'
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
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)

  async function save() {
    setBusy(true)
    setError(null)
    try {
      await putSetting('signIn', { allow, block: current.block })
      onDone()
    } catch (err) {
      setError(setupErrorText(err, 'admin.settings.saveFailed'))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="flex flex-col gap-4">
      {error !== null && <Notice tone="danger">{error}</Notice>}
      <PatternList
        label={t('admin.setup.signin.domains')}
        values={allow}
        onChange={setAllow}
        placeholder="example.com"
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
