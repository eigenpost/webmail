/**
 * A compact set of pressable choices, one pressed at a time: the sheet's tabs and the calendar's
 * Week and Month. A choice that can't be made here shows disabled with its reason.
 */
import type { ReactNode } from 'react'
import { ToggleGroup } from '@base-ui/react/toggle-group'
import { Button } from '@eigenpost/ui/components/button'
import { Toggle } from '@eigenpost/ui/components/toggle'
import { Unavailable } from '@eigenpost/ui/components/unavailable'

export interface SegmentedItem<V extends string> {
  value: V
  label: string
  icon?: ReactNode
  /** Shown disabled with this reason. */
  unavailable?: string
}

const ITEM = 'h-7 w-auto gap-1.5 px-2 text-sm font-medium pointer-coarse:h-11 pointer-coarse:w-auto'

export function Segmented<V extends string>({
  label,
  value,
  items,
  onChange,
}: {
  /** The group's accessible name. */
  label: string
  value: V
  items: SegmentedItem<V>[]
  onChange: (value: V) => void
}) {
  return (
    <ToggleGroup
      aria-label={label}
      value={[value]}
      onValueChange={(next: V[]) => {
        // Pressing the pressed one again keeps it: one is always chosen.
        const chosen = next[0]
        if (chosen !== undefined && chosen !== value) onChange(chosen)
      }}
      className="flex items-center gap-0.5"
    >
      {items.map((item) =>
        item.unavailable !== undefined ? (
          <Unavailable key={item.value} reason={item.unavailable}>
            <Button type="button" variant="ghost" size="sm" className={ITEM}>
              {item.icon}
              {item.label}
            </Button>
          </Unavailable>
        ) : (
          <Toggle key={item.value} value={item.value} className={ITEM}>
            {item.icon}
            {item.label}
          </Toggle>
        ),
      )}
    </ToggleGroup>
  )
}
