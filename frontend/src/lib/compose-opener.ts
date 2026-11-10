import type { ComposeInitialValues } from '@/components/compose-view'

/**
 * The open compose that `values`' button on the same message already opened, if any: a
 * message's Reply, Reply all, Forward and Forward as attachment each open one compose.
 */
export function sameOpener<T extends { initialValues?: ComposeInitialValues }>(
  sessions: T[],
  values: ComposeInitialValues | undefined,
): T | undefined {
  const origin = values?.origin
  if (values?.openedAs === undefined || origin === undefined) return undefined
  return sessions.find((session) => {
    const other = session.initialValues?.origin
    return (
      session.initialValues?.openedAs === values.openedAs &&
      other !== undefined &&
      other.folder === origin.folder &&
      other.uid === origin.uid &&
      other.uidValidity === origin.uidValidity
    )
  })
}
