/**
 * Setup's frame, in the sign-in screen's look: the brand above one card holding the shared wizard, its
 * steps along the top as a bar of segments with "Step 2 of 6", the screen's title, then the screen.
 * On a phone the card sits near the top, where the keyboard leaves it in view.
 */
import { useEffect, type ReactNode } from 'react'
import { BrandLogo } from '@imapio/session/brand-logo'
import { brand, useBrand } from '@imapio/session/brand'
import { Card, CardContent } from '@imapio/ui/components/card'
import { Wizard, WizardActions } from '@/wizard'
import { useT, type TranslationKey } from '@/i18n'
import { SETUP_STEPS, type SetupScreen } from '@/setup/setup-steps'

/** Steps setup finishes without: marked Optional, with Skip. */
const OPTIONAL: ReadonlySet<string> = new Set(['brand'])

const STEP_LABEL: Record<(typeof SETUP_STEPS)[number], TranslationKey> = {
  server: 'admin.setup.step.server',
  administrator: 'admin.setup.step.administrator',
  signin: 'admin.setup.step.signin',
  hosts: 'admin.setup.step.hosts',
  brand: 'admin.setup.step.brand',
  twoFactor: 'admin.setup.step.twoFactor',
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
        <CardContent>
          <Wizard
            layout="bar"
            headingLevel="h1"
            label={t('admin.setup.steps')}
            steps={SETUP_STEPS.map((step) => ({ id: step, label: t(STEP_LABEL[step]), optional: OPTIONAL.has(step) }))}
            current={screen === 'code' ? -1 : screen === 'ready' ? SETUP_STEPS.length : SETUP_STEPS.findIndex((step) => step === screen)}
            title={title}
          >
            {children}
          </Wizard>
        </CardContent>
      </Card>
    </main>
  )
}

/** The row of buttons under a screen: Back at the start; Skip, on a step setup can do without, and the way on at the end. */
export function SetupActions({ back, onSkip, skipDisabled, children }: { back?: ReactNode; onSkip?: () => void; skipDisabled?: boolean; children?: ReactNode }) {
  return (
    <WizardActions back={back} onSkip={onSkip} skipDisabled={skipDisabled}>
      {children}
    </WizardActions>
  )
}
