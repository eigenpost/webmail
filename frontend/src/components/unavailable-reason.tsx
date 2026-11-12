/** Why a menu item can't run here, after its label (`lib/unavailable.ts`). The space keeps the
 * item's name readable ("Report spam No Spam folder"); a flex row doesn't draw it. */
export function UnavailableReason({ reason }: { reason: string }) {
  return (
    <>
      {' '}
      <span className="ml-auto pl-4 text-xs">{reason}</span>
    </>
  )
}
