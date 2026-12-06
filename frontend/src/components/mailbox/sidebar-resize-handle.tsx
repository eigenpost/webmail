import { ResizeHandle, type ResizeHandleProps } from '@eigenpost/ui/components/resize-handle'
import { useSidebar } from '@eigenpost/ui/components/sidebar'
import { useLayoutMode } from '@/hooks/use-layout-mode'
import { useT } from '@/i18n'

/** The folder sidebar's handle: only while the sidebar is expanded, never below 768 px. */
export function SidebarResizeHandle(props: Omit<ResizeHandleProps, 'aria-label'>) {
  const { state } = useSidebar()
  const layoutMode = useLayoutMode()
  const t = useT()
  if (state !== 'expanded' || layoutMode === 'phone') return null
  return <ResizeHandle aria-label={t('shell.mailbox.resizeFolders')} {...props} />
}
