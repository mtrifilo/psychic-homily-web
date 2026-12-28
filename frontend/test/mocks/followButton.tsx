/** Stand-in for `components/shared/FollowButton` that shows what it was given. */
export function FollowButton({
  entityType,
  entityId,
  label = 'Follow',
}: {
  entityType: string
  entityId: number | string
  label?: string
}) {
  return (
    <button type="button" data-follows={`${entityType}/${entityId}`}>
      {label}
    </button>
  )
}
