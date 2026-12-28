// Imported directly, not through the `components/shared` barrel: the window
// pages have no other dependency on that barrel, and going through it would
// pull all ~30 shared components into their module graph to use two of them.
import { FollowButton } from '@/components/shared/FollowButton'
import { ShareButton } from '@/components/shared/ShareButton'

/** 44px tall on a phone, the touch target; the small button's 32px from `sm`. */
const TARGET_CLASS = 'h-11 sm:h-8'

/**
 * Follow and Share, beside the meta line of every window page (tonight, this
 * weekend, this week, next 4 weeks, and the dated night and week).
 *
 * Follow names the CITY because the heading above it names a window: a bare
 * "Follow" there could be read as following this week.
 *
 * Viewer state is resolved in the browser, so the server HTML these pages
 * cache stays the same for everyone.
 */
export function SceneWindowActions({
  slug,
  city,
  sharePath,
  shareLabel,
}: {
  slug: string
  city: string
  /** Site-relative path that Share hands out. */
  sharePath: string
  /** Accessible name for Share, naming the period it shares. */
  shareLabel: string
}) {
  return (
    <div className="flex flex-wrap items-center gap-2">
      <FollowButton
        entityType="scenes"
        entityId={slug}
        label={`Follow ${city}`}
        className={TARGET_CLASS}
      />
      <ShareButton path={sharePath} ariaLabel={shareLabel} className={TARGET_CLASS} />
    </div>
  )
}
