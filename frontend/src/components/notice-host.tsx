import { Button } from '@/components/ui/button'
import { Notice, type NoticeTone } from '@/components/ui/notice'

export interface NoticeMessage {
  tone: NoticeTone
  text: string
  action?: { label: string; onAction: () => void }
}

/**
 * The one bottom message (spec 014 FR-001..FR-004, research R2). Render it inside
 * `SidebarInset`: it is positioned absolutely against the inset (which is `relative` and
 * never scrolls), so it sits at the bottom centre of the main area and follows the
 * sidebar's width without reading it. Out of flow, so nothing shifts.
 * Below 768 px the sidebar is a sheet and the inset is the full width: 16 px margins.
 *
 * The tints are translucent, so the message sits on an opaque `bg-background` card.
 */
export function NoticeHost({ notice, onClose }: { notice: NoticeMessage | null; onClose: () => void }) {
  if (notice === null) return null
  const { action } = notice
  return (
    <div className="pointer-events-none absolute inset-x-0 bottom-4 z-40 flex justify-center px-4">
      <div className="pointer-events-auto w-full max-w-[480px] rounded-lg bg-background shadow-lg ring-1 ring-foreground/5">
        <Notice
          tone={notice.tone}
          onClose={onClose}
          className="border"
          action={
            action && (
              <Button
                type="button"
                variant="outline"
                size="xs"
                onClick={() => {
                  action.onAction()
                  onClose()
                }}
              >
                {action.label}
              </Button>
            )
          }
        >
          {notice.text}
        </Notice>
      </div>
    </div>
  )
}
