/**
 * `BrandLogo` is the one logo place: the brand's logo (its dark one in dark mode), else the product
 * name, at the brand's logo height and never wider than 240. `compact` is for where there is no room
 * for a logo (the icon rail): the brand's icon, else the logo, else the name's first letter as a
 * square mark. Neutral colours only; the brand pair is for highlights, not the logo. Both modes'
 * logos are in the page and the theme's class picks one, so a change of mode needs no re-render.
 */
import { brand as currentBrand, useBrand } from './brand'
import type { CSSProperties, ReactNode } from 'react'
import { cn } from '@imapio/ui/lib/utils'

/** The first letter of the name as a square mark, in place of a logo. */
function Mark({ name }: { name: string }) {
  return (
    <span
      aria-hidden="true"
      className="flex size-6 shrink-0 items-center justify-center rounded-md bg-primary text-sm font-semibold text-primary-foreground"
    >
      {name.charAt(0).toUpperCase()}
    </span>
  )
}

export function BrandLogo({ compact = false, className }: { compact?: boolean; className?: string }) {
  useBrand()
  const name = currentBrand.name
  const light = currentBrand.logoUrl ?? null
  // The dark logo, else the light one: the getter already falls back.
  const dark = currentBrand.logoDarkUrl ?? null
  const iconUrl = currentBrand.iconUrl

  if (compact && iconUrl) {
    return <img src={iconUrl} alt={name} className={cn('size-6 rounded-md object-contain', className)} />
  }

  // The brand's height where the whole logo shows, its proportions kept, never wider than 240.
  const imageClass = compact ? 'size-6 object-contain' : 'w-auto max-w-60 object-contain'
  const imageStyle: CSSProperties | undefined = compact ? undefined : { height: currentBrand.logoHeight }
  const nameShown: ReactNode = compact ? (
    <span role="img" aria-label={name} className="flex">
      <Mark name={name} />
    </span>
  ) : (
    <span className="flex min-w-0 items-center gap-2">
      <Mark name={name} />
      <span className="truncate font-semibold">{name}</span>
    </span>
  )
  const show = (url: string | null) => (url === null ? nameShown : <img src={url} alt={name} className={imageClass} style={imageStyle} />)

  if (light === null && dark === null) {
    return <span className={cn('flex min-w-0', className)}>{nameShown}</span>
  }
  if (light === dark) {
    return <span className={cn('flex min-w-0', className)}>{show(light)}</span>
  }
  return (
    <span className={cn('flex min-w-0', className)}>
      <span className="flex min-w-0 dark:hidden">{show(light)}</span>
      <span className="hidden min-w-0 dark:flex">{show(dark)}</span>
    </span>
  )
}
