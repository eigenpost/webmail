/**
 * Setup's frame, in the sign-in screen's look: the brand above one card, the steps along its top as
 * a bar of segments with "Step 2 of 6", the screen's title, then the screen. On a phone the card
 * sits near the top, where the keyboard leaves it in view.
 */
import { useEffect, type ReactNode } from 'react'
import { BrandLogo } from '@imapio/session/brand-logo'
import { brand, useBrand } from '@imapio/session/brand'
import { Card, CardContent, CardHeader, CardTitle } from '@imapio/ui/components/card'
import { cn } from '@imapio/ui/lib/utils'
import { useT, type TranslationKey } from '@/i18n'
import { SETUP_STEPS, type SetupScreen } from '@/setup/setup-steps'

const STEP_LABEL: Record<(typeof SETUP_STEPS)[number], TranslationKey> = {
  server: 'admin.setup.step.server',
  administrator: 'admin.setup.step.administrator',
  signin: 'admin.setup.step.signin',
  hosts: 'admin.setup.step.hosts',
  brand: 'admin.setup.step.brand',
  twoFactor: 'admin.setup.step.twoFactor',
}

function StepBar({ screen }: { screen: SetupScreen }) {
  const t = useT()
  // Before the first step every segment is ahead; on Ready every one is done.
  const index = screen === 'code' ? -1 : screen === 'ready' ? SETUP_STEPS.length : SETUP_STEPS.findIndex((step) => step === screen)
  return (
    <div className="flex flex-col gap-2">
      <ol aria-label={t('admin.setup.steps')} className="flex gap-1">
        {SETUP_STEPS.map((step, i) => (
          <li
            key={step}
            aria-current={i === index ? 'step' : undefined}
            className={cn(
              'h-1 flex-1 rounded-full transition-colors duration-(--motion-fast)',
              i < index ? 'bg-primary' : i === index ? 'bg-primary/45' : 'bg-foreground/12',
            )}
          >
            <span className="sr-only">
              {i < index ? t('admin.setup.stepDone', { step: t(STEP_LABEL[step]) }) : t(STEP_LABEL[step])}
            </span>
          </li>
        ))}
      </ol>
      {index >= 0 && index < SETUP_STEPS.length && (
        <p aria-hidden="true" className="text-xs text-muted-foreground tabular-nums">
          {t('admin.setup.stepOf', { step: index + 1, count: SETUP_STEPS.length })}
        </p>
      )}
    </div>
  )
}

export function SetupShell({ screen, title, children }: { screen: SetupScreen; title: string; children: ReactNode }) {
  const t = useT()
  useBrand()
  const name = brand.name
  useEffect(() => {
    document.title = t('admin.documentTitle', { section: t('admin.setup.title'), brand: name })
  }, [t, name])

  return (
    <main className="relative flex min-h-app flex-col items-center justify-start gap-6 bg-background p-4 pt-8 text-foreground sm:justify-center sm:p-6">
      <BrandLogo className="text-sm" />
      <Card className="w-full max-w-md">
        <CardHeader className="gap-4">
          <StepBar screen={screen} />
          <CardTitle>
            <h1 className="text-lg font-semibold tracking-tight text-balance">{title}</h1>
          </CardTitle>
        </CardHeader>
        <CardContent>{children}</CardContent>
      </Card>
    </main>
  )
}

/** The row of buttons under a screen: Back at the start, the way on at the end. */
export function SetupActions({ back, children }: { back?: ReactNode; children: ReactNode }) {
  return (
    <div className="mt-2 flex flex-wrap-reverse items-center justify-between gap-2">
      <div className="flex items-center gap-2">{back}</div>
      <div className="ms-auto flex flex-wrap items-center gap-2">{children}</div>
    </div>
  )
}
