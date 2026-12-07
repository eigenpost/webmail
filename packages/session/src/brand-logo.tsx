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

/** The first letter of the name as a square mark, in place of a logo; Eigenpost's own mark without a brand. */
function Mark({ name, product = false }: { name: string; product?: boolean }) {
  if (product) {
    return (
      // Inside the app the chevrons stand on the page itself; the tiled version is kept for icons that need
      // a plate (tabs, home screens). The top chevron takes the ink of each mode, so it shows on both.
      <svg aria-hidden="true" viewBox="0 -1 140 162" className="size-6 shrink-0">
        <g fill="none" strokeWidth="30" strokeLinecap="round" strokeLinejoin="round">
          <polyline className="stroke-[#1F3D34] dark:stroke-[#F7F5F0]" points="15,60 70,14 125,60" />
          <polyline className="stroke-[#E4572E] dark:stroke-[#FF6B42]" points="15,100 70,146 125,100" />
        </g>
      </svg>
    )
  }
  return (
    <span
      aria-hidden="true"
      className="flex size-6 shrink-0 items-center justify-center rounded-md bg-primary text-sm font-semibold text-primary-foreground"
    >
      {name.charAt(0).toUpperCase()}
    </span>
  )
}

/**
 * Eigenpost's wordmark without a brand, where there is room for it: Geist SemiBold outlines with the mark as
 * the dot of the i, so it looks the same before the font loads. Letters and the upper chevron take the
 * mode's ink; the lower chevron is the highlight.
 */
function ProductWordmark() {
  return (
    <svg
      role="img"
      aria-label="Eigenpost"
      viewBox="0 -982 4716 1144"
      className="h-6 w-auto shrink-0 text-[#1F3D34] dark:text-[#F7F5F0]"
    >
      <path fill="currentColor" d="M301 12Q221 12 162 -22Q103 -57 71 -120Q39 -183 39 -267Q39 -351 71 -414Q103 -476 162 -511Q220 -546 298 -546Q374 -546 432 -512Q489 -478 520 -414Q551 -350 551 -260V-231H172Q176 -161 210 -126Q245 -90 302 -90Q345 -90 373 -110Q402 -129 413 -164L544 -156Q522 -78 458 -33Q393 12 301 12ZM172 -317H419Q415 -382 382 -414Q349 -445 298 -445Q247 -445 213 -412Q180 -379 172 -317ZM641 0V-534H769V0ZM1118 162Q1048 162 998 143Q948 124 917 90Q887 55 875 10L1007 1Q1017 31 1042 48Q1066 65 1118 65Q1177 65 1209 39Q1241 12 1241 -44V-112Q1222 -73 1180 -49Q1138 -26 1086 -26Q1020 -26 968 -59Q917 -91 888 -150Q859 -208 859 -285Q859 -362 888 -421Q916 -479 967 -513Q1018 -546 1084 -546Q1142 -546 1184 -520Q1226 -494 1245 -451V-534H1370V-47Q1370 21 1339 68Q1307 115 1251 138Q1194 162 1118 162ZM1116 -126Q1173 -126 1207 -169Q1241 -211 1242 -286Q1243 -336 1227 -372Q1212 -407 1184 -427Q1155 -446 1116 -446Q1057 -446 1024 -403Q992 -359 992 -286Q992 -213 1025 -170Q1059 -126 1116 -126ZM1721 12Q1641 12 1582 -22Q1523 -57 1491 -120Q1459 -183 1459 -267Q1459 -351 1491 -414Q1523 -476 1582 -511Q1640 -546 1718 -546Q1794 -546 1852 -512Q1909 -478 1940 -414Q1971 -350 1971 -260V-231H1592Q1596 -161 1630 -126Q1665 -90 1722 -90Q1765 -90 1793 -110Q1822 -129 1833 -164L1964 -156Q1942 -78 1878 -33Q1813 12 1721 12ZM1592 -317H1839Q1835 -382 1802 -414Q1769 -445 1718 -445Q1667 -445 1633 -412Q1600 -379 1592 -317ZM2061 0V-534H2177L2182 -384L2167 -390Q2175 -446 2200 -480Q2225 -514 2261 -530Q2297 -546 2340 -546Q2399 -546 2440 -520Q2480 -494 2501 -449Q2522 -403 2522 -343V0H2394V-302Q2394 -347 2385 -378Q2376 -409 2356 -426Q2335 -442 2301 -442Q2250 -442 2220 -406Q2189 -370 2189 -302V0ZM2642 150V-534H2765L2768 -420L2755 -426Q2775 -485 2821 -515Q2866 -546 2927 -546Q3003 -546 3053 -508Q3104 -470 3129 -407Q3154 -344 3154 -267Q3154 -190 3129 -127Q3103 -64 3053 -26Q3002 12 2926 12Q2886 12 2852 -2Q2817 -16 2793 -42Q2768 -68 2758 -103L2770 -113V150ZM2896 -92Q2954 -92 2988 -138Q3021 -185 3021 -267Q3021 -349 2988 -396Q2954 -442 2896 -442Q2857 -442 2829 -423Q2801 -403 2786 -364Q2770 -325 2770 -267Q2770 -209 2785 -170Q2800 -131 2829 -111Q2857 -92 2896 -92ZM3475 12Q3396 12 3337 -22Q3277 -57 3245 -120Q3212 -183 3212 -267Q3212 -352 3245 -414Q3277 -477 3337 -511Q3396 -546 3475 -546Q3554 -546 3613 -511Q3672 -477 3704 -414Q3737 -352 3737 -267Q3737 -183 3704 -120Q3672 -57 3613 -22Q3554 12 3475 12ZM3475 -92Q3537 -92 3570 -138Q3604 -184 3604 -267Q3604 -349 3570 -396Q3537 -442 3475 -442Q3413 -442 3379 -396Q3345 -349 3345 -267Q3345 -184 3379 -138Q3413 -92 3475 -92ZM4043 12Q3962 12 3908 -11Q3855 -34 3827 -75Q3799 -116 3795 -168L3926 -174Q3933 -132 3960 -109Q3987 -86 4044 -86Q4089 -86 4112 -100Q4136 -115 4136 -146Q4136 -164 4128 -176Q4119 -188 4095 -197Q4070 -206 4023 -215Q3942 -229 3896 -250Q3850 -270 3832 -301Q3813 -332 3813 -378Q3813 -453 3870 -499Q3928 -546 4039 -546Q4116 -546 4166 -522Q4215 -497 4240 -457Q4266 -416 4270 -366L4140 -360Q4139 -385 4128 -405Q4117 -425 4095 -437Q4073 -448 4037 -448Q3992 -448 3969 -430Q3945 -412 3945 -382Q3945 -361 3955 -347Q3964 -333 3987 -324Q4010 -316 4050 -309Q4132 -297 4180 -276Q4228 -255 4249 -224Q4269 -192 4269 -148Q4269 -71 4208 -30Q4146 12 4043 12ZM4573 0Q4493 0 4455 -37Q4418 -74 4418 -153V-659H4546V-165Q4546 -128 4562 -113Q4578 -99 4612 -99H4687V0ZM4334 -435V-534H4687V-435Z" />
      <g fill="none" strokeWidth="90" strokeLinecap="round" strokeLinejoin="round">
        <polyline stroke="currentColor" points="586,-837 705,-937 825,-837" />
        <polyline className="stroke-[#E4572E] dark:stroke-[#FF6B42]" points="586,-750 705,-650 825,-750" />
      </g>
    </svg>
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
  const nameShown: ReactNode = shown === null && !compact ? (
    <ProductWordmark />
  ) : compact ? (
    <span role="img" aria-label={name} className="flex">
      <Mark name={name} product={shown === null} />
    </span>
  ) : (
    <span className="flex min-w-0 items-center gap-2">
      <Mark name={name} product={shown === null} />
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
