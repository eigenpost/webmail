/**
 * `BrandLogo` is the one logo place: the brand's logo (its dark one in dark mode), else the product
 * name, at the brand's logo height and never wider than 240. `compact` is for where there is no room
 * for a logo (the icon rail): the brand's icon, else the logo, else the name's first letter as a
 * square mark. Neutral colours only; the brand pair is for highlights, not the logo. Both modes'
 * logos are in the page and the theme's class picks one, so a change of mode needs no re-render.
 *
 * A brand may set a logo background per mode, for a logo that doesn't show on the page: the logo and
 * the icon then sit on a plate of that colour with the brand's radius. The plate is read from the
 * brand object rather than from `--logo-background` alone, because CSS can't add padding only when a
 * variable is set, and because dark mode without its own plate uses light's.
 */
import { brand as currentBrand, useBrand } from './brand'
import type { CSSProperties, ReactNode } from 'react'
import type { BrandSurfaces } from '@eigenpost/api/types'
import { cn } from '@eigenpost/ui/lib/utils'

const HEX = /^#[0-9a-f]{6}$/i

/** A mode's plate colour, when it sets a valid one. */
function plateOf(surfaces: BrandSurfaces | null | undefined): string | null {
  const value = surfaces?.logoBackground?.trim()
  return value !== undefined && HEX.test(value) ? value : null
}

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
  const shown = useBrand()
  const name = currentBrand.name
  const iconUrl = currentBrand.iconUrl ?? null
  // The compact mark is the icon when there is one, in both modes.
  const icon = compact && iconUrl !== null
  const light = icon ? iconUrl : (currentBrand.logoUrl ?? null)
  // The dark logo, else the light one: the getter already falls back.
  const dark = icon ? iconUrl : (currentBrand.logoDarkUrl ?? null)
  const plateLight = plateOf(shown?.surfacesLight)
  const plateDark = plateOf(shown?.surfaces) ?? plateLight

  // The brand's height where the whole logo shows, its proportions kept, never wider than 240.
  const imageClass = icon ? 'size-6 rounded-md object-contain' : compact ? 'size-6 object-contain' : 'w-auto max-w-60 object-contain'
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
  const show = (url: string | null, plate: string | null) => {
    if (url === null) return nameShown
    const image = <img src={url} alt={name} className={imageClass} style={imageStyle} />
    if (plate === null) return image
    // The compact mark's plate is tighter, so it still fits the icon rail.
    return (
      <span className={cn('flex min-w-0 shrink-0 rounded-lg', compact ? 'p-1' : 'px-2 py-1.5')} style={{ background: plate }}>
        {image}
      </span>
    )
  }

  if (light === dark && (light === null || plateLight === plateDark)) {
    return <span className={cn('flex min-w-0', className)}>{show(light, plateLight)}</span>
  }
  return (
    <span className={cn('flex min-w-0', className)}>
      <span className="flex min-w-0 dark:hidden">{show(light, plateLight)}</span>
      <span className="hidden min-w-0 dark:flex">{show(dark, plateDark)}</span>
    </span>
  )
}
