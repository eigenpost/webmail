/**
 * The pieces the sender card shares between Eigenpost's own sender and the invitation sender: a saved
 * password replaced but never shown, Send test with its answer, and the invitation sender's group.
 */
import { useId, useState } from 'react'
import { ApiError, testSystemMail } from '@eigenpost/api'
import type { SystemMailTest } from '@eigenpost/api/types'
import { Button } from '@eigenpost/ui/components/button'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Notice } from '@eigenpost/ui/components/notice'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { Segmented, StatusBadge } from '@/sections/admin-shared'
import { useAdministratorAddress } from '@/setup/setup-address'
import { adminErrorText } from '@/use-admin'
import { useT, type TranslationKey } from '@/i18n'
import type { InvitationsDraft } from '@/sections/settings-sender-draft'

const STAGE_TEXT = {
  connect: 'admin.settings.systemMail.stage.connect',
  tls: 'admin.settings.systemMail.stage.tls',
  auth: 'admin.settings.systemMail.stage.auth',
  send: 'admin.settings.systemMail.stage.send',
} as const satisfies Record<string, TranslationKey>

/** What a test of a sender answered, for the form values it was sent with. */
type SenderTestAnswer = { sent: string; ok: true } | { sent: string; ok: false; text: string }

/**
 * Send test for one sender, as typed, before or after saving. Its answer speaks for the values it was
 * sent with; a change hides it.
 */
export function SenderTest({ body, reason }: { body: SystemMailTest; reason: string | undefined }) {
  const t = useT()
  const administrator = useAdministratorAddress(null)
  const [testing, setTesting] = useState(false)
  const [answer, setAnswer] = useState<SenderTestAnswer | null>(null)
  const current = JSON.stringify(body)
  const shown = answer !== null && answer.sent === current ? answer : null

  async function run() {
    setTesting(true)
    setAnswer(null)
    try {
      await testSystemMail(body)
      setAnswer({ sent: current, ok: true })
    } catch (err) {
      const text =
        err instanceof ApiError && err.code === 'system_mail_failed' && err.stage !== undefined
          ? t(STAGE_TEXT[err.stage])
          : adminErrorText(err, 'admin.settings.systemMail.testFailed')
      setAnswer({ sent: current, ok: false, text })
    } finally {
      setTesting(false)
    }
  }

  return (
    <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
      <UnavailableIf reason={reason}>
        <Button type="button" variant="outline" disabled={testing} onClick={() => void run()}>
          {testing ? t('admin.settings.systemMail.sending') : t('admin.settings.systemMail.sendTest')}
        </Button>
      </UnavailableIf>
      {shown?.ok === true && (
        <p role="status" className="basis-full text-sm break-words text-success">
          {administrator
            ? t('admin.settings.systemMail.testSent', { address: administrator })
            : t('admin.settings.systemMail.testSentAnywhere')}
        </p>
      )}
      {shown?.ok === false && (
        <Notice tone="danger" className="basis-full">
          {shown.text}
        </Notice>
      )}
    </div>
  )
}

/** User name and password, the password saved shown as such until replaced. */
export function SenderCredentials({
  id,
  username,
  onUsername,
  password,
  onPassword,
  passwordSet,
  replacing,
  onReplacing,
  disabled,
}: {
  /** The prefix of the fields' ids: `-username` and `-password` follow it. */
  id: string
  username: string
  onUsername: (value: string) => void
  password: string
  onPassword: (value: string) => void
  passwordSet: boolean
  replacing: boolean
  onReplacing: (replacing: boolean) => void
  disabled: boolean
}) {
  const t = useT()
  return (
    <div className="grid gap-4 sm:grid-cols-2">
      <div className="flex min-w-0 flex-col gap-1.5">
        <Label htmlFor={`${id}-username`}>{t('auth.credentials.username')}</Label>
        <Input
          id={`${id}-username`}
          dir="ltr"
          autoComplete="off"
          spellCheck={false}
          value={username}
          disabled={disabled}
          onChange={(event) => onUsername(event.target.value)}
        />
      </div>
      <div className="flex min-w-0 flex-col gap-1.5">
        <Label htmlFor={`${id}-password`}>{t('auth.fields.password')}</Label>
        {replacing ? (
          <div className="flex gap-2">
            <Input
              id={`${id}-password`}
              type="password"
              autoComplete="new-password"
              className="min-w-0 flex-1"
              value={password}
              disabled={disabled}
              onChange={(event) => onPassword(event.target.value)}
            />
            {passwordSet && (
              <Button
                type="button"
                variant="ghost"
                disabled={disabled}
                onClick={() => {
                  onReplacing(false)
                  onPassword('')
                }}
              >
                {t('common.cancel')}
              </Button>
            )}
          </div>
        ) : (
          <div className="flex h-8 items-center gap-3 pointer-coarse:h-11">
            <span id={`${id}-password`} className="flex-1 text-sm text-muted-foreground">
              {t('admin.settings.passwordSet')}
            </span>
            <Button type="button" variant="outline" size="sm" disabled={disabled} onClick={() => onReplacing(true)}>
              {t('admin.providers.replace')}
            </Button>
          </div>
        )}
      </div>
    </div>
  )
}

/**
 * The invitation sender, on the same server as the sender above. Without the sender above it can't be
 * set, so it shows disabled with that reason.
 */
export function InvitationsGroup({
  id,
  draft,
  onChange,
  passwordSet,
  heldBy,
  testBody,
  testReason,
  busy,
}: {
  /** The prefix of the group's ids: `-from`, `-username` and `-password` follow it. */
  id: string
  draft: InvitationsDraft
  onChange: (draft: InvitationsDraft) => void
  passwordSet: boolean
  /** Why the group can't be used now: the sender above has no From. */
  heldBy: string | undefined
  testBody: SystemMailTest
  /** Why Send test can't run now, when the group itself can be used. */
  testReason: string | undefined
  busy: boolean
}) {
  const t = useT()
  const headingId = useId()
  const disabled = busy || heldBy !== undefined
  const off = draft.from.trim() === ''
  const set = (part: Partial<InvitationsDraft>) => onChange({ ...draft, ...part })

  return (
    <fieldset
      aria-labelledby={headingId}
      aria-describedby={heldBy === undefined ? undefined : `${id}-held`}
      disabled={disabled}
      className="flex min-w-0 flex-col gap-4 border-t pt-6"
    >
      <div className="flex flex-col gap-1">
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
          <h3 id={headingId} className="text-sm font-semibold">
            {t('admin.settings.systemMail.invitations.title')}
          </h3>
          {off && <StatusBadge tone="neutral">{t('admin.settings.systemMail.invitations.off')}</StatusBadge>}
        </div>
        {heldBy !== undefined && (
          <p id={`${id}-held`} className="text-sm text-muted-foreground">
            {heldBy}
          </p>
        )}
      </div>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${id}-from`}>{t('admin.settings.systemMail.from')}</Label>
        <Input
          id={`${id}-from`}
          dir="ltr"
          autoComplete="off"
          spellCheck={false}
          placeholder="Invitations <invites@example.com>"
          value={draft.from}
          disabled={disabled}
          onChange={(event) => set({ from: event.target.value })}
        />
      </div>
      <div className="flex flex-col gap-1.5">
        <span id={`${id}-signin`} className="text-sm font-medium">
          {t('admin.settings.systemMail.signIn')}
        </span>
        <Segmented
          labelledBy={`${id}-signin`}
          value={draft.mode}
          disabled={disabled}
          options={[
            { value: 'password', label: t('admin.settings.systemMail.withPassword') },
            { value: 'none', label: t('admin.settings.systemMail.noSignIn') },
          ]}
          onChange={(mode) => set({ mode })}
        />
      </div>
      {draft.mode === 'password' && (
        <SenderCredentials
          id={id}
          username={draft.username}
          onUsername={(username) => set({ username })}
          password={draft.password}
          onPassword={(password) => set({ password })}
          passwordSet={passwordSet}
          replacing={draft.replacing}
          onReplacing={(replacing) => set({ replacing })}
          disabled={disabled}
        />
      )}
      <SenderTest body={testBody} reason={heldBy === undefined ? testReason : undefined} />
    </fieldset>
  )
}
