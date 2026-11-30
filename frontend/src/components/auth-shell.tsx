/**
 * `AuthShell` frames the signed-out screens (sign-in, two-factor) in the app's own look:
 * default tokens and a shadcn `Card` with the brand (`BrandLogo`) above it.
 */
import { type ReactNode } from 'react'
import { BrandLogo } from '@/components/brand-logo'
import { Card, CardContent, CardHeader, CardTitle } from '@imapio/ui/components/card'

export interface AuthShellProps {
  title: string
  /** One muted line under the title, e.g. the site of an app asking for access. */
  subtitle?: ReactNode
  children: ReactNode
}

export function AuthShell({ title, subtitle, children }: AuthShellProps) {
  return (
    <div className="relative flex min-h-app flex-col items-center justify-center gap-6 bg-background p-4 text-foreground sm:p-6">
      <BrandLogo className="text-sm" />

      <Card className="w-full max-w-sm">
        <CardHeader>
          <CardTitle>
            <h1>{title}</h1>
          </CardTitle>
          {subtitle !== undefined && <p className="text-sm break-all text-muted-foreground">{subtitle}</p>}
        </CardHeader>
        <CardContent>{children}</CardContent>
      </Card>
    </div>
  )
}
