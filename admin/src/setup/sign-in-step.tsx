import { useState } from 'react'
import { getSettings, putSetting } from '@eigenpost/api'
import type { AccessSetting, Setting } from '@eigenpost/api/types'
import { Button } from '@eigenpost/ui/components/button'
import { Notice } from '@eigenpost/ui/components/notice'
import { addToList, applySignIn, signInAnswer } from '@/access-answers'
import { AnswerGroup } from '@/sections/access-rows'
import { domainOf } from '@/patterns'
import { SetupActions, SetupShell } from '@/setup/setup-shell'
import { StepLoadError, StepSkeleton } from '@/setup/setup-load'
import { setupErrorText } from '@/setup/setup-errors'
import { useAdminLoad } from '@/use-admin'
import { useT } from '@/i18n'

/** Mail for the install's own domains (or, before someone else's server, the administrator's domain), or for anyone. */
type Purpose = 'own' | 'anyone'

/**
 * What the server is for, asked in place of who can sign in: the answer sets the same rules the Access page shows,
 * where anything finer is set afterwards.
 */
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
        <PurposeForm access={data.access} domain={domainOf(address)} onDone={onDone} />
      )}
    </SetupShell>
  )
}

function PurposeForm({ access: setting, domain, onDone }: { access: Setting<AccessSetting>; domain: string; onDone: () => void }) {
  const t = useT()
  const access = setting.value
  // A server Eigenpost installed has domains of its own; in front of someone else's, the administrator's domain stands for them.
  const ownDomains = access.rules.some((rule) => rule.match === 'own')
  // Nothing chosen yet starts on the narrower answer, though the default lets anyone in; a resumed setup shows what was saved.
  const [purpose, setPurpose] = useState<Purpose>(setting.source !== 'default' && signInAnswer(access.rules) === 'anyone' ? 'anyone' : 'own')
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)

  function rulesFor(answer: Purpose) {
    if (answer === 'anyone') return applySignIn(access.rules, 'anyone')
    if (ownDomains) return applySignIn(access.rules, 'organization')
    return addToList(applySignIn(access.rules, 'listed'), 'signIn', domain)
  }

  async function save() {
    setBusy(true)
    setError(null)
    try {
      await putSetting('access', { ...access, rules: rulesFor(purpose) })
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
      <AnswerGroup<Purpose>
        question={t('admin.setup.purpose.question')}
        value={purpose}
        disabled={busy}
        options={[
          ownDomains
            ? { value: 'own', label: t('admin.setup.purpose.organization'), detail: t('admin.setup.purpose.organizationDetail') }
            : { value: 'own', label: t('admin.setup.purpose.domain', { domain }), detail: t('admin.setup.purpose.domainDetail', { domain }) },
          { value: 'anyone', label: t('admin.setup.purpose.anyone'), detail: t('admin.setup.purpose.anyoneDetail') },
        ]}
        onChoose={setPurpose}
      />
      <SetupActions>
        <Button type="button" disabled={busy} onClick={() => void save()}>
          {busy ? t('admin.saving') : t('admin.setup.continue')}
        </Button>
      </SetupActions>
    </div>
  )
}
