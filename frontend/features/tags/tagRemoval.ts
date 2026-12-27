import { isSameUserId, type User } from '@/features/auth/authUser'
import { isCrewTagCategory, type EntityTag } from './types'

type Viewer = Pick<User, 'id' | 'is_admin' | 'user_tier'>

/**
 * Whether the server would let this viewer remove this tag application.
 *
 * Mirrors `TagService.RemoveTagFromEntity`: a crew tag answers only to the
 * viewer's tier, whoever added it and whoever owns the collection; every other
 * tag answers to its adder, the collection's creator, or an admin. A rule added
 * on one side must be added on the other, or the button offers a removal the
 * server refuses.
 */
export function canRemoveTag(
  tag: Pick<EntityTag, 'category' | 'added_by_user_id'>,
  viewer: Viewer | null | undefined,
  isCollectionCreator: boolean
): boolean {
  if (!viewer) return false
  if (viewer.is_admin) return true
  if (isCrewTagCategory(tag.category)) {
    return (
      viewer.user_tier === 'trusted_contributor' ||
      viewer.user_tier === 'local_ambassador'
    )
  }
  return isCollectionCreator || isSameUserId(viewer.id, tag.added_by_user_id)
}
