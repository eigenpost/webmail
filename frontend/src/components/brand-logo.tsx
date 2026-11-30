/**
 * `BrandLogo` is the one logo place: the supplied logo when `brand.logoUrl`
 * is set, else the product name. `compact` is the icon rail's form: the logo, or the
 * name's first letter as a square mark. Neutral colours only; the brand pair is for
 * highlights, not the logo.
 */
import { brand as currentBrand, useBrand } from '@/lib/brand'
import { cn } from '@imapio/ui/lib/utils'

export function BrandLogo({ compact = false, className }: { compact?: boolean; className?: string }) {
  useBrand()
  const brand = { name: currentBrand.name, logoUrl: currentBrand.logoUrl }
  if (brand.logoUrl) {
    return (
      <img
        src={brand.logoUrl}
        alt={brand.name}
        className={cn('h-6 object-contain', compact ? 'w-6' : 'w-auto max-w-40', className)}
      />
    )
  }

  const mark = (
    <span
      aria-hidden="true"
      className="flex size-6 shrink-0 items-center justify-center rounded-md bg-primary text-sm font-semibold text-primary-foreground"
    >
      {brand.name.charAt(0).toUpperCase()}
    </span>
  )

  if (compact) {
    return (
      <span role="img" aria-label={brand.name} className={cn('flex', className)}>
        {mark}
      </span>
    )
  }

  return (
    <span className={cn('flex min-w-0 items-center gap-2', className)}>
      {mark}
      <span className="truncate font-semibold">{brand.name}</span>
    </span>
  )
}
