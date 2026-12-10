/**
 * "Set up a second factor": the whole page after a password sign-in on a domain that requires one,
 * before any mail. Three choices, an authenticator app, a passkey (disabled where the browser has
 * none) or an email code to the recovery address; the recovery codes once the first is added; then the
 * mail. No grant is asked: the sign-in just now is the proof. Sign out leaves without one.
 *
 * Until a factor is set, only the factor routes answer, so the recovery address can't be read here: the
 * email code starts without one, and asks where codes go when the server says there is none.
 */
import { useState } from 'react'
import { KeyRoundIcon, MailIcon, SmartphoneIcon } from 'lucide-react'
import type { AddedFactor } from '@eigenpost/api/types'
import { AuthShell } from '@eigenpost/session/auth-shell'
import { passkeysAvailable } from '@eigenpost/session/passkey'
import { Button } from '@eigenpost/ui/components/button'
import { Notice } from '@eigenpost/ui/components/notice'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { EmailEnroll, PasskeyEnroll, RecoveryCodesView, TotpEnroll } from '@/components/factor-enroll'
import { useSession } from '@/hooks/use-session'
import { getSession, logout, setAccessToken, startEmailFactor, startPasskeyFactor, startTotpFactor } from '@/lib/api'
import { useT } from '@/i18n'

type Stage = { kind: 'choose' } | { kind: 'totp' } | { kind: 'passkey' } | { kind: 'email' } | { kind: 'codes'; codes: string[] }

export function SecondFactorSetupScreen() {
  const t = useT()
  const { setAuthenticated, setUnauthenticated } = useSession()
  const [stage, setStage] = useState<Stage>({ kind: 'choose' })
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  /** A factor is in place: a fresh session, and on into the mail. */
  async function finish() {
    setBusy(true)
    setError(null)
    try {
      const session = await getSession()
      setAccessToken(session.accessToken)
      setAuthenticated(session.userId, session.isAdministrator, session.twoFactorEnabled)
    } catch (err) {
      console.warn('Could not refresh the session after adding a second factor', err)
      setError(t('auth.setup.failed'))
      setBusy(false)
    }
  }

  function added({ recoveryCodes }: AddedFactor) {
    if (recoveryCodes !== null && recoveryCodes.length > 0) setStage({ kind: 'codes', codes: recoveryCodes })
    else void finish()
  }

  function signOut() {
    setBusy(true)
    logout()
      .catch((err: unknown) => console.warn('Signing out failed', err))
      .finally(() => {
        setBusy(false)
        setUnauthenticated()
      })
  }

  return (
    <AuthShell title={stage.kind === 'codes' ? t('auth.setup.codesTitle') : t('auth.setup.title')}>
      {error !== null && (
        <Notice tone="danger" className="mb-4">
          {error}
        </Notice>
      )}

      {stage.kind === 'choose' && (
        <div className="flex flex-col gap-2">
          <Button type="button" variant="outline" className="h-auto w-full justify-start gap-3 py-3" onClick={() => setStage({ kind: 'totp' })}>
            <SmartphoneIcon />
            {t('auth.setup.app')}
          </Button>
          <UnavailableIf reason={passkeysAvailable() ? undefined : t('auth.passkey.unsupported')}>
            <Button type="button" variant="outline" className="h-auto w-full justify-start gap-3 py-3" onClick={() => setStage({ kind: 'passkey' })}>
              <KeyRoundIcon />
              {t('auth.setup.passkey')}
            </Button>
          </UnavailableIf>
          <Button type="button" variant="outline" className="h-auto w-full justify-start gap-3 py-3" onClick={() => setStage({ kind: 'email' })}>
            <MailIcon />
            {t('auth.setup.email')}
          </Button>
        </div>
      )}

      {stage.kind === 'totp' && <TotpEnroll start={() => startTotpFactor(undefined)} onAdded={added} />}
      {stage.kind === 'passkey' && <PasskeyEnroll start={() => startPasskeyFactor(undefined)} onAdded={added} />}
      {stage.kind === 'email' && <EmailEnroll start={(address) => startEmailFactor(undefined, address)} askAddress={false} onAdded={added} />}
      {stage.kind === 'codes' && <RecoveryCodesView codes={stage.codes} doneLabel={t('auth.setup.continue')} onDone={() => void finish()} />}

      <div className="mt-3 flex flex-col gap-1">
        {(stage.kind === 'totp' || stage.kind === 'passkey' || stage.kind === 'email') && (
          <Button type="button" variant="ghost" disabled={busy} onClick={() => setStage({ kind: 'choose' })}>
            {t('auth.setup.back')}
          </Button>
        )}
        {stage.kind !== 'codes' && (
          <Button type="button" variant="ghost" disabled={busy} onClick={signOut}>
            {t('auth.setup.signOut')}
          </Button>
        )}
      </div>
    </AuthShell>
  )
}
