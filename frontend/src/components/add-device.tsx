/**
 * Add a device: an app password for the phone or computer at hand, named from the browser. An
 * iPhone, iPad or Mac gets it inside a profile the mail server signs, by Install on the device itself
 * or a QR code anywhere else; the link works for a few minutes. Android has no profiles, so it gets the
 * password once to copy, and the DAVx5 link where the calendar offers one. Outlook, on any device, finds
 * the servers itself and gets a mail password to paste. An Apple device also gets a name for the inbox,
 * and the choice of mail alone, as one part of a profile failing fails all of it. The person can pick another kind than the one
 * at hand; a computer that is neither phone starts on iPhone or iPad.
 */
import { useContext, useEffect, useId, useState } from 'react'
import { DownloadIcon } from 'lucide-react'
import type { AppleDeviceLink, AppPasswordScope } from '@eigenpost/api/types'
import { useBrand } from '@eigenpost/session/brand'
import { Button, buttonVariants } from '@eigenpost/ui/components/button'
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@eigenpost/ui/components/dialog'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { StatusBadge } from '@eigenpost/ui/components/status-badge'
import { AppPasswordSteps, CreatedView, MakeOnce } from '@/components/app-password-steps'
import { Segmented, type SegmentedItem } from '@/components/calendar/segmented'
import { QrCode } from '@/components/qr-code'
import { CalendarContext } from '@/context/calendar-context'
import { useOpenPhoneLink } from '@/hooks/use-phone-link'
import { createAppleDeviceLink, createAppPassword } from '@/lib/api'
import { deviceKind, isApple, type DeviceKind } from '@/lib/device-kind'
import { t as translate, useT } from '@/i18n'

/** The name the device gets unless the person types another; product names stay as they are. */
function deviceName(kind: DeviceKind): string {
  switch (kind) {
    case 'iphone':
      return 'iPhone'
    case 'ipad':
      return 'iPad'
    case 'mac':
      return 'Mac'
    case 'android-phone':
      return translate('settings.devices.androidPhone')
    case 'android-tablet':
      return translate('settings.devices.androidTablet')
    case 'computer':
      return translate('settings.devices.device')
  }
}

/** What Add a device sets up: an Apple device by profile, or an app password for Android or Outlook. */
type Target = 'apple' | 'android' | 'outlook'

/** The kinds offered on this device: its own, Outlook anywhere, and on a computer either phone. */
function targets(kind: DeviceKind, scope: AppPasswordScope): SegmentedItem<Target>[] {
  const apple: SegmentedItem<Target> = { value: 'apple', label: kind === 'mac' ? 'Mac' : translate('settings.devices.forApple') }
  const android: SegmentedItem<Target> = { value: 'android', label: 'Android' }
  const outlook: SegmentedItem<Target> = {
    value: 'outlook',
    label: 'Outlook',
    unavailable: scope === 'calendar' ? translate('settings.devices.outlookNoCalendar') : undefined,
  }
  if (kind === 'computer') return [apple, android, outlook]
  return [isApple(kind) ? apple : android, outlook]
}

/** The name the app password gets: the device, or Outlook. */
function targetName(target: Target, kind: DeviceKind): string {
  if (target === 'outlook') return 'Outlook'
  if (target === 'apple') return deviceName(isApple(kind) ? kind : 'iphone')
  return deviceName(kind === 'android-tablet' ? kind : 'android-phone')
}

/** The name, numbered past the ones in use: a second iPhone is "iPhone 2". */
function freeName(base: string, taken: readonly string[] | null): string {
  if (taken === null || !taken.includes(base)) return base
  for (let n = 2; ; n++) {
    const name = `${base} ${n}`
    if (!taken.includes(name)) return name
  }
}

/** The longest inbox name a profile takes. */
const INBOX_NAME_MAX = 64

/** What the device calls the inbox unless the person types another: the brand and the mailbox, "Acme Invoice". */
function inboxNameFor(brandName: string | undefined, address: string): string {
  const mailbox = address.split('@')[0] ?? ''
  if (!brandName || mailbox === '') return address
  const name = `${brandName} ${mailbox.charAt(0).toUpperCase()}${mailbox.slice(1)}`
  return name.length > INBOX_NAME_MAX ? address : name
}

interface AddDeviceDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  accountId: string
  /** The mailbox's address: the inbox's name when none is given. */
  address: string
  /** `both` from Security; `calendar` from the calendar's phone setup. */
  scope: AppPasswordScope
  /** The names the mailbox already has; `null` when not known. */
  taken: readonly string[] | null
  /** An app password was made. */
  onCreated?: () => void
}

export function AddDeviceDialog({ open, onOpenChange, accountId, address, scope, taken, onCreated }: AddDeviceDialogProps) {
  const t = useT()
  const [kind] = useState(deviceKind)
  // What is being set up: this device's own kind first, or another the person picks.
  const [target, setTarget] = useState<Target>(() => (isApple(kind) || kind === 'computer' ? 'apple' : 'android'))
  // What was made stays on screen until Done: a stray click beside it would lose it.
  const [made, setMade] = useState(false)
  // Bumped by Make a new one: the steps start over, as a grant works only once.
  const [round, setRound] = useState(0)
  const [name, setName] = useState<string | null>(null)
  const brandName = useBrand()?.name
  // Null until typed in: the suggestion.
  const [typedInboxName, setTypedInboxName] = useState<string | null>(null)
  const inboxName = typedInboxName ?? inboxNameFor(brandName, address)
  const inboxNameId = useId()
  const inboxHintId = useId()

  function close() {
    setMade(false)
    setName(null)
    setTypedInboxName(null)
    onOpenChange(false)
  }

  return (
    <Dialog
      open={open}
      disablePointerDismissal={made}
      onOpenChange={(next) => {
        if (!next) {
          setMade(false)
          setName(null)
          setTypedInboxName(null)
        }
        onOpenChange(next)
      }}
    >
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>{t('settings.devices.add')}</DialogTitle>
        </DialogHeader>
        {!made && (
          <Segmented
            label={t('settings.devices.device')}
            value={target}
            items={targets(kind, scope)}
            onChange={(next) => {
              setTarget(next)
              setName(null)
              setRound((value) => value + 1)
            }}
          />
        )}
        <AppPasswordSteps
          key={round}
          initialName={name ?? freeName(targetName(target, kind), taken)}
          // Outlook syncs no calendars: its password is for mail alone.
          scope={target === 'outlook' ? 'mail' : target === 'apple' && scope === 'both' ? undefined : scope}
          initialScope={scope}
          nameLabel={target === 'apple' ? t('settings.devices.deviceName') : undefined}
          fields={
            target === 'apple' && (
              <div className="flex flex-col gap-1.5">
                <Label htmlFor={inboxNameId}>{t('settings.devices.inboxName')}</Label>
                <Input
                  id={inboxNameId}
                  autoComplete="off"
                  maxLength={INBOX_NAME_MAX}
                  placeholder={address}
                  aria-describedby={inboxHintId}
                  value={inboxName}
                  onChange={(event) => setTypedInboxName(event.target.value)}
                />
                <p id={inboxHintId} className="text-sm text-muted-foreground">
                  {t('settings.devices.inboxNameHint')}
                </p>
              </div>
            )
          }
          taken={taken}
          close={close}
        >
          {({ step, name: chosen, scope: fixedScope, refuseName }) =>
            target === 'apple' ? (
              <MakeOnce
                step={step}
                make={(grant) =>
                  createAppleDeviceLink(accountId, { grant, name: chosen, scope: fixedScope, description: inboxName.trim() }).then((link) => ({
                    link,
                    endsAt: linkEnd(link),
                  }))
                }
                failed={translate('settings.appPasswords.createFailed')}
                onRefusedName={refuseName}
                onMade={() => {
                  setMade(true)
                  setName(chosen)
                  onCreated?.()
                }}
              >
                {({ link, endsAt }) => (
                  <DeviceLinkView
                    link={link}
                    endsAt={endsAt}
                    kind={kind}
                    onAgain={() => {
                      setMade(false)
                      setRound((value) => value + 1)
                    }}
                    onDone={step.close}
                  />
                )}
              </MakeOnce>
            ) : (
              <MakeOnce
                step={step}
                make={(grant) => createAppPassword(accountId, { grant, name: chosen, scope: fixedScope })}
                failed={translate('settings.appPasswords.createFailed')}
                onRefusedName={refuseName}
                onMade={() => {
                  setMade(true)
                  onCreated?.()
                }}
              >
                {(created) => (
                  <CreatedView created={created} onDone={step.close}>
                    {target === 'outlook' && <p className="text-sm text-muted-foreground">{t('settings.devices.nextOutlook')}</p>}
                    {/* The DAVx5 link opens only on the phone itself. */}
                    {target === 'android' && created.scope !== 'mail' && kind !== 'computer' && <Davx5Button accountId={accountId} />}
                  </CreatedView>
                )}
              </MakeOnce>
            )
          }
        </AppPasswordSteps>
      </DialogContent>
    </Dialog>
  )
}

/**
 * When the link closes, on this device's clock: the server's own span from making it to its expiry,
 * counted from now, so a clock that disagrees with the server's can't shorten or stretch it.
 */
function linkEnd(link: AppleDeviceLink): number {
  const span = Date.parse(link.expiresAt) - Date.parse(link.createdAt)
  return Number.isFinite(span) && span > 0 ? Date.now() + span : Date.parse(link.expiresAt)
}

/** The seconds left until `endsAt`, counting down once a second, 0 once it passed. */
function useSecondsLeft(endsAt: number): number {
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    const timer = setInterval(() => {
      const next = Date.now()
      setNow(next)
      if (next >= endsAt) clearInterval(timer)
    }, 1000)
    return () => clearInterval(timer)
  }, [endsAt])
  return Math.max(0, Math.ceil((endsAt - now) / 1000))
}

function minutesSeconds(seconds: number): string {
  return `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, '0')}`
}

interface DeviceLinkViewProps {
  link: AppleDeviceLink
  endsAt: number
  kind: DeviceKind
  onAgain: () => void
  onDone: () => void
}

/** Install on an iPhone, iPad or Mac; a QR code anywhere else; Expired once the link closes. */
function DeviceLinkView({ link, endsAt, kind, onAgain, onDone }: DeviceLinkViewProps) {
  const t = useT()
  const captionId = useId()
  const left = useSecondsLeft(endsAt)

  if (left === 0) {
    return (
      <div className="flex flex-col gap-4">
        <p role="status" className="text-sm font-medium">
          {t('settings.devices.expired')}
        </p>
        <Button type="button" className="w-full" onClick={onAgain}>
          {t('settings.devices.again')}
        </Button>
      </div>
    )
  }

  const onDevice = isApple(kind)
  return (
    <div className="flex flex-col gap-4">
      {onDevice ? (
        <div className="flex flex-col gap-2">
          <a href={link.url} autoFocus className={buttonVariants({ size: 'lg', className: 'w-full' })}>
            <DownloadIcon />
            {t('settings.devices.install')}
          </a>
          <p className="text-sm text-muted-foreground">{kind === 'mac' ? t('settings.devices.nextMac') : t('settings.devices.nextIos')}</p>
        </div>
      ) : (
        <div className="flex flex-col items-center gap-3">
          <QrCode text={link.url} labelledBy={captionId} />
          <p id={captionId} className="text-sm text-muted-foreground">
            {t('settings.devices.scan')}
          </p>
          <a href={link.url} className={buttonVariants({ variant: 'outline', className: 'w-full' })}>
            <DownloadIcon />
            {t('settings.devices.download')}
          </a>
        </div>
      )}
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="text-sm text-muted-foreground tabular-nums">{t('settings.devices.worksFor', { time: minutesSeconds(left) })}</span>
        {!link.signed && <StatusBadge tone="warning">{t('settings.devices.unverified')}</StatusBadge>}
      </div>
      <Button type="button" variant={onDevice ? 'outline' : 'default'} className="w-full" onClick={onDone}>
        {t('settings.appPasswords.done')}
      </Button>
    </div>
  )
}

/** The DAVx5 link, where this account's calendars offer phone setup. */
function Davx5Button({ accountId }: { accountId: string }) {
  const t = useT()
  // Outside the signed-in app (a component rendered alone) there are no calendars to offer.
  const calendars = useContext(CalendarContext)
  const { open, opening } = useOpenPhoneLink(accountId)
  const source = calendars?.sources.find((item) => item.kind === 'account' && item.id === accountId)
  if (source === undefined || !source.phoneSetup || source.sync === null) return null
  return (
    <Button type="button" variant="outline" className="w-full" disabled={opening} onClick={() => void open()}>
      {t('settings.devices.openDavx5')}
    </Button>
  )
}
