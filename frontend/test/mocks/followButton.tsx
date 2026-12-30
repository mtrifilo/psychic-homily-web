/** Stand-in for `components/shared/FollowButton` that shows what it was given. */
export function FollowButton({
  entityType,
  entityId,
  subject,
  className,
}: {
  entityType: string
  entityId: number | string
  subject?: string
  className?: string
}) {
  return (
    <button type="button" className={className} data-follows={`${entityType}/${entityId}`}>
      Follow{subject ? ` ${subject}` : ''}
    </button>
  )
}
