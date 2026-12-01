/**
 * The last screen: two-factor for the administrator, offered as in the webmail (the password proves
 * it's them, then the authenticator app's QR code and a code from it, then the recovery codes shown
 * once, to copy or download), or skipped. Finish ends setup, after asking if none of the admin app's
 * addresses reaches this server yet: from then on the admin app opens only there.
 */
import { useEffect, useId, useState, type FormEvent } from 'react'
import QRCode from 'qrcode'
import { DownloadIcon, ShieldCheckIcon } from 'lucide-react'
import { ApiError, enrollTwoFactor, finishSetup, getSettings, verifyAction, verifyTwoFactor } from '@imapio/api'
import { Button } from '@imapio/ui/components/button'
import { Input } from '@imapio/ui/components/input'
import { Label } from '@imapio/ui/components/label'
import { Notice } from '@imapio/ui/components/notice'
import { useSession } from '@imapio/session/use-session'
import { ConfirmDialog, CopyButton, StatusBadge } from '@/sections/admin-shared'
import { reaches } from '@/admin-host-rules'
import { SetupActions, SetupShell } from '@/setup/setup-shell'
import { isSetupOver, setupErrorText } from '@/setup/setup-errors'
import { useT } from '@/i18n'

type Stage = 'offer' | 'password' | 'enroll' | 'codes'

export function TwoFactorStep({
  password: knownPassword,
  onBack,
  onFinished,
  onOver,
}: {
  /** The password typed at the administrator step; `null` after a reload. */
  password: string | null
  onBack: () => void
  onFinished: () => void
  onOver: () => void
}) {
  const t = useT()
  const { session, setTwoFactorEnabled } = useSession()
  const alreadyOn = session.status === 'authenticated' && session.twoFactorEnabled
  const [stage, setStage] = useState<Stage>('offer')
  const [grant, setGrant] = useState<string | null>(null)
  const [codes, setCodes] = useState<string[]>([])
  const [finishing, setFinishing] = useState(false)
  const [error, setError] = useState<string | null>(null)

  /** Moves to `next`; an error from the stage left behind goes with it, so only one ever shows. */
  function go(next: Stage) {
    setError(null)
    setStage(next)
  }

  /** Proves it's them with the password; `wrong` when it isn't theirs. */
  async function verify(password: string): Promise<'ok' | 'wrong' | 'failed'> {
    setError(null)
    try {
      setGrant(await verifyAction('two_factor_on', 'password', password))
      go('enroll')
      return 'ok'
    } catch (err) {
      if (err instanceof ApiError && (err.code === 'invalid_credentials' || err.code === 'invalid_password')) {
        go('password')
        return 'wrong'
      }
      setError(setupErrorText(err, 'admin.setup.twoFactor.startFailed'))
      return 'failed'
    }
  }

  const [unreachable, setUnreachable] = useState<string[] | null>(null)

  /** Finishes, unless no admin host answers yet: then the dialog asks first. */
  async function finish() {
    setFinishing(true)
    setError(null)
    let hosts: string[] = []
    try {
      hosts = (await getSettings()).adminHosts.value.hosts ?? []
    } catch (err) {
      // Only a check before finishing: without the list, finishing goes ahead.
      console.warn('Could not load the admin hosts to check them', err)
    }
    const answers = await Promise.all(hosts.map(reaches))
    if (hosts.length > 0 && !answers.includes(true)) {
      setFinishing(false)
      setUnreachable(hosts)
      return
    }
    await finishNow()
  }

  async function finishNow() {
    setFinishing(true)
    setError(null)
    try {
      await finishSetup()
      onFinished()
    } catch (err) {
      setFinishing(false)
      if (isSetupOver(err)) onOver()
      else setError(setupErrorText(err, 'admin.setup.finishFailed'))
    }
  }

  const finishButton = (
    <Button type="button" disabled={finishing} onClick={() => void finish()}>
      {finishing ? t('admin.setup.finishing') : t('admin.setup.finish')}
    </Button>
  )

  return (
    <SetupShell screen="twoFactor" title={t('admin.setup.twoFactor.title')}>
      <div className="flex flex-col gap-4">
        {/* Enrolment shows its own errors at its field. */}
        {error !== null && stage !== 'enroll' && <Notice tone="danger">{error}</Notice>}

        {stage === 'offer' && (
          <>
            <div className="flex items-center gap-3 rounded-lg border px-3 py-3">
              <ShieldCheckIcon aria-hidden="true" className="size-4 shrink-0 text-muted-foreground" />
              <span className="min-w-0 flex-1 text-sm font-medium">{t('admin.setup.twoFactor.app')}</span>
              <StatusBadge tone={alreadyOn ? 'good' : 'neutral'}>{alreadyOn ? t('admin.setup.twoFactor.on') : t('admin.setup.twoFactor.off')}</StatusBadge>
            </div>
            <SetupActions
              back={
                <Button type="button" variant="ghost" disabled={finishing} onClick={onBack}>
                  {t('admin.setup.back')}
                </Button>
              }
            >
              {alreadyOn ? (
                finishButton
              ) : (
                <>
                  <Button type="button" variant="outline" disabled={finishing} onClick={() => void finish()}>
                    {finishing ? t('admin.setup.finishing') : t('admin.setup.skip')}
                  </Button>
                  <Button
                    type="button"
                    disabled={finishing}
                    onClick={() => {
                      if (knownPassword === null) go('password')
                      else void verify(knownPassword)
                    }}
                  >
                    {t('admin.setup.twoFactor.setUp')}
                  </Button>
                </>
              )}
            </SetupActions>
          </>
        )}

        {stage === 'password' && <PasswordForm onVerify={verify} onCancel={() => go('offer')} />}

        {stage === 'enroll' && grant !== null && (
          <EnrollForm
            grant={grant}
            onCancel={() => go('offer')}
            onEnabled={(recoveryCodes) => {
              setTwoFactorEnabled(true)
              setCodes(recoveryCodes)
              go('codes')
            }}
          />
        )}

        {stage === 'codes' && (
          <>
            <div className="flex flex-col gap-1.5">
              <div className="flex items-center justify-between gap-2">
                <h2 className="text-sm font-medium">{t('admin.setup.twoFactor.recoveryCodes')}</h2>
                <span className="flex items-center">
                  <CopyButton text={codes.join('\n')} label={t('admin.setup.twoFactor.copyCodes')} />
                  <Button type="button" variant="ghost" size="icon-sm" aria-label={t('admin.setup.twoFactor.downloadCodes')} onClick={() => downloadCodes(codes)}>
                    <DownloadIcon />
                  </Button>
                </span>
              </div>
              <ul dir="ltr" className="grid grid-cols-2 gap-x-4 gap-y-1 rounded-lg bg-muted/50 px-3 py-2.5 font-mono text-sm tabular-nums">
                {codes.map((code) => (
                  <li key={code}>{code}</li>
                ))}
              </ul>
            </div>
            <SetupActions>{finishButton}</SetupActions>
          </>
        )}
      </div>
      <ConfirmDialog
        open={unreachable !== null}
        title={t('admin.setup.notReachableTitle')}
        body={t('admin.setup.notReachable', { hosts: (unreachable ?? []).join(', ') })}
        confirm={t('admin.setup.finish')}
        destructive={false}
        failed="admin.setup.finishFailed"
        onConfirm={finishNow}
        onClose={() => setUnreachable(null)}
      />
    </SetupShell>
  )
}

/** The recovery codes as a text file, one per line. */
function downloadCodes(codes: string[]) {
  const url = URL.createObjectURL(new Blob([`${codes.join('\n')}\n`], { type: 'text/plain' }))
  const link = document.createElement('a')
  link.href = url
  link.download = 'recovery-codes.txt'
  link.click()
  URL.revokeObjectURL(url)
}

function PasswordForm({ onVerify, onCancel }: { onVerify: (password: string) => Promise<'ok' | 'wrong' | 'failed'>; onCancel: () => void }) {
  const t = useT()
  const id = useId()
  const [password, setPassword] = useState('')
  const [wrong, setWrong] = useState(false)
  const [busy, setBusy] = useState(false)

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setBusy(true)
    setWrong(false)
    const result = await onVerify(password)
    setBusy(false)
    if (result === 'wrong') setWrong(true)
  }

  return (
    <form className="flex flex-col gap-4" onSubmit={(event) => void handleSubmit(event)}>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${id}-password`}>{t('auth.fields.password')}</Label>
        <Input
          id={`${id}-password`}
          type="password"
          required
          autoFocus
          autoComplete="current-password"
          value={password}
          aria-invalid={wrong}
          aria-describedby={wrong ? `${id}-error` : undefined}
          onChange={(event) => setPassword(event.target.value)}
        />
        {wrong && (
          <p id={`${id}-error`} role="alert" className="text-sm text-destructive">
            {t('auth.accountPassword.wrongPassword')}
          </p>
        )}
      </div>
      <SetupActions
        back={
          <Button type="button" variant="ghost" disabled={busy} onClick={onCancel}>
            {t('admin.setup.back')}
          </Button>
        }
      >
        <Button type="submit" disabled={busy}>
          {busy ? t('admin.setup.checking') : t('admin.setup.continue')}
        </Button>
      </SetupActions>
    </form>
  )
}

function EnrollForm({ grant, onCancel, onEnabled }: { grant: string; onCancel: () => void; onEnabled: (codes: string[]) => void }) {
  const t = useT()
  const id = useId()
  const [uri, setUri] = useState<string | null>(null)
  const [qr, setQr] = useState<string | null>(null)
  const [code, setCode] = useState('')
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    let current = true
    enrollTwoFactor(grant)
      .then(async ({ provisioningUri }) => {
        if (!current) return
        setUri(provisioningUri)
        const image = await QRCode.toDataURL(provisioningUri, { margin: 1, width: 352 })
        if (current) setQr(image)
      })
      .catch((err: unknown) => {
        console.warn('Two-factor enrolment failed to start', err)
        if (current) setError(setupErrorText(err, 'admin.setup.twoFactor.startFailed'))
      })
    return () => {
      current = false
    }
  }, [grant])

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setBusy(true)
    setError(null)
    try {
      const { recoveryCodes } = await verifyTwoFactor(code.trim())
      onEnabled(recoveryCodes)
    } catch (err) {
      setError(err instanceof ApiError && err.code === 'invalid_code' ? t('auth.errors.codeRejected') : setupErrorText(err, 'admin.setup.twoFactor.verifyFailed'))
    } finally {
      setBusy(false)
    }
  }

  if (uri === null) {
    return error !== null ? (
      <Notice
        tone="danger"
        action={
          <Button type="button" variant="outline" size="sm" onClick={onCancel}>
            {t('admin.setup.back')}
          </Button>
        }
      >
        {error}
      </Notice>
    ) : (
      <p role="status" className="text-sm text-muted-foreground">
        {t('admin.loading')}
      </p>
    )
  }

  const secret = new URL(uri).searchParams.get('secret') ?? uri
  return (
    <form className="flex flex-col gap-4" onSubmit={(event) => void handleSubmit(event)}>
      {qr !== null && (
        // White behind the code in both themes: scanners read dark on light.
        <img src={qr} alt={t('admin.setup.twoFactor.qrAlt')} className="mx-auto size-44 rounded-lg bg-white p-1" />
      )}
      <div className="flex flex-col gap-1.5">
        <span id={`${id}-key-label`} className="text-sm font-medium">
          {t('admin.setup.twoFactor.key')}
        </span>
        <div className="flex items-start gap-1 rounded-md bg-muted/60 py-1 ps-2.5 pe-1">
          <code aria-labelledby={`${id}-key-label`} dir="ltr" className="min-w-0 flex-1 py-1 font-mono text-xs break-all">
            {secret}
          </code>
          <CopyButton text={secret} label={t('admin.setup.twoFactor.copyKey')} />
        </div>
      </div>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${id}-code`}>{t('admin.setup.twoFactor.code')}</Label>
        <Input
          id={`${id}-code`}
          inputMode="numeric"
          autoComplete="one-time-code"
          autoFocus
          required
          dir="ltr"
          className="font-mono tabular-nums"
          value={code}
          aria-invalid={error !== null}
          aria-describedby={error !== null ? `${id}-error` : undefined}
          onChange={(event) => setCode(event.target.value)}
        />
        {error !== null && (
          <p id={`${id}-error`} role="alert" className="text-sm text-destructive">
            {error}
          </p>
        )}
      </div>
      <SetupActions
        back={
          <Button type="button" variant="ghost" disabled={busy} onClick={onCancel}>
            {t('admin.setup.back')}
          </Button>
        }
      >
        <Button type="submit" disabled={busy}>
          {busy ? t('admin.setup.checking') : t('admin.setup.twoFactor.turnOn')}
        </Button>
      </SetupActions>
    </form>
  )
}
