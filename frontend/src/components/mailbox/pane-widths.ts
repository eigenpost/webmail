import { useEffect, useState } from 'react'
import type { usePreferences } from '@/context/preferences-context'
import { DEFAULT_PREFERENCES, preferenceOf, WIDTH_BOUNDS } from '@/lib/preferences'

/** The message pane's floor next to the list. */
export const MESSAGE_PANE_MIN = 384
/** From this width the list's default is `WIDE_LIST_DEFAULT` instead of 384 px. */
const WIDE_LIST_FROM = 1440
const WIDE_LIST_DEFAULT = 448

/** `px` within `min`–`max`; `min` wins when the range is empty. */
function clampWidth(px: number, min: number, max: number): number {
  return Math.max(min, Math.min(max, px))
}

/** The element's content width in px, kept current by a ResizeObserver; 0 until
 * measured (and where ResizeObserver is missing). */
function useElementWidth<T extends HTMLElement>() {
  const [element, setElement] = useState<T | null>(null)
  const [width, setWidth] = useState(0)
  useEffect(() => {
    if (!element || typeof ResizeObserver === 'undefined') return
    const observer = new ResizeObserver((entries) => {
      const entry = entries[entries.length - 1]
      if (entry) setWidth(entry.contentRect.width)
    })
    observer.observe(element)
    return () => observer.disconnect()
  }, [element])
  return [setElement, width] as const
}

/** A live width during a drag or key sequence, tied to the saved value it started from:
 * once that changes (the commit, "Reset layout", another device) it no longer applies. */
interface WidthOverride {
  px: number
  base: number | undefined
}
/**
 * The folder sidebar's, the list's and the right sheet's widths: the saved preference, or the live value while a
 * handle is moved. What shows is clamped so the message pane keeps MESSAGE_PANE_MIN; the clamped
 * value is never saved, only a handle's commit writes the preference.
 */
export function usePaneWidths({
  singlePane,
  preferences,
  setPreference,
}: {
  singlePane: boolean
  preferences: ReturnType<typeof usePreferences>['preferences']
  setPreference: ReturnType<typeof usePreferences>['setPreference']
}) {
  const [appRef, appWidth] = useElementWidth<HTMLDivElement>()
  const [mailRef, mailWidth] = useElementWidth<HTMLDivElement>()
  const [sidebarOverride, setSidebarOverride] = useState<WidthOverride | null>(null)
  const [listOverride, setListOverride] = useState<WidthOverride | null>(null)
  const [sheetOverride, setSheetOverride] = useState<WidthOverride | null>(null)
  const viewportWidth = appWidth > 0 ? appWidth : window.innerWidth
  const sidebarBounds = WIDTH_BOUNDS.sidebarWidth
  const listBounds = WIDTH_BOUNDS.listWidth
  const sidebarDefault = DEFAULT_PREFERENCES.sidebarWidth
  const listDefault = viewportWidth >= WIDE_LIST_FROM ? WIDE_LIST_DEFAULT : DEFAULT_PREFERENCES.listWidth
  const sidebarWanted =
    sidebarOverride && sidebarOverride.base === preferences.sidebarWidth
      ? sidebarOverride.px
      : preferenceOf(preferences, 'sidebarWidth')
  const listWanted =
    listOverride && listOverride.base === preferences.listWidth
      ? listOverride.px
      : (preferences.listWidth ?? listDefault)
  // The sidebar leaves room for the message pane, and from 1024 px for the narrowest list.
  const sidebarMax =
    appWidth > 0
      ? clampWidth(appWidth - MESSAGE_PANE_MIN - (singlePane ? 0 : listBounds.min), sidebarBounds.min, sidebarBounds.max)
      : sidebarBounds.max
  const sidebarWidth = clampWidth(sidebarWanted, sidebarBounds.min, sidebarMax)
  // The list gets what the mail area (measured, so after the sidebar or its rail) has
  // beyond the message pane's floor.
  const listMax =
    mailWidth > 0 ? clampWidth(mailWidth - MESSAGE_PANE_MIN, listBounds.min, listBounds.max) : listBounds.max
  const listWidth = clampWidth(listWanted, listBounds.min, listMax)
  const sheetBounds = WIDTH_BOUNDS.sheetWidth
  const sheetWidth =
    sheetOverride && sheetOverride.base === preferences.sheetWidth
      ? sheetOverride.px
      : preferenceOf(preferences, 'sheetWidth')

  return {
    appRef,
    mailRef,
    sidebar: {
      value: sidebarWidth,
      min: sidebarBounds.min,
      max: sidebarMax,
      defaultValue: sidebarDefault,
      onChange: (px: number) => setSidebarOverride({ px, base: preferences.sidebarWidth }),
      onCommit: (px: number) => {
        setSidebarOverride(null)
        setPreference('sidebarWidth', px)
      },
    },
    list: {
      value: listWidth,
      min: listBounds.min,
      max: listMax,
      defaultValue: listDefault,
      onChange: (px: number) => setListOverride({ px, base: preferences.listWidth }),
      onCommit: (px: number) => {
        setListOverride(null)
        setPreference('listWidth', px)
      },
    },
    // The right sheet takes its own width; when the mail can't spare it, it lies over the reading
    // area instead of squeezing it, so it needs no clamp here.
    sheet: {
      value: sheetWidth,
      min: sheetBounds.min,
      max: sheetBounds.max,
      defaultValue: DEFAULT_PREFERENCES.sheetWidth,
      onChange: (px: number) => setSheetOverride({ px, base: preferences.sheetWidth }),
      onCommit: (px: number) => {
        setSheetOverride(null)
        setPreference('sheetWidth', px)
      },
    },
  }
}
