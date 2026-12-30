/** Stand-in for `components/shared/FollowButton` that shows what it was given. */
export function FollowButton({
  entityType,
  entityId,
  subject,
}: {
  entityType: string
  entityId: number | string
  subject?: string
}) {
  return (
    <button type="button" data-follows={`${entityType}/${entityId}`}>
      Follow{subject ? ` ${subject}` : ''}
    </button>
  )
}
