/**
 * `AuthShell` frames the signed-out screens (sign-in, two-factor) in the app's own look:
 * default tokens, a shadcn `Card` with the sidebar's brand above it, and the theme toggle.
 */
import { type ReactNode } from 'react'
import { MailIcon } from 'lucide-react'
import { ThemeToggle } from '@/components/theme-toggle'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'

export interface AuthShellProps {
  title: string
  children: ReactNode
}

export function AuthShell({ title, children }: AuthShellProps) {
  return (
    <div className="relative flex min-h-app flex-col items-center justify-center gap-6 bg-background p-4 text-foreground sm:p-6">
      <div className="absolute top-4 right-4 sm:top-6 sm:right-6">
        <ThemeToggle />
      </div>

      <div className="flex items-center gap-2 text-sm font-semibold">
        <MailIcon className="size-4" aria-hidden="true" />
        <span>Imapio</span>
      </div>

      <Card className="w-full max-w-sm">
        <CardHeader>
          <CardTitle>
            <h1>{title}</h1>
          </CardTitle>
        </CardHeader>
        <CardContent>{children}</CardContent>
      </Card>
    </div>
  )
}
