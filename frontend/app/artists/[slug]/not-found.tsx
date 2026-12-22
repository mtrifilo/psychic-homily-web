import NotFound from '@/app/not-found'
import { ReloadBeforeNotFound } from '@/components/shared/ReloadBeforeNotFound'

/**
 * The proxy answers an unknown artist slug with a 404 before this route
 * renders, so the page calls `notFound()` when its artist read failed (a
 * 5xx, a 429, a network error) or the artist was removed since the proxy's
 * check. The first case is temporary, and its result can be replayed from
 * the router cache after the backend recovers, so a not-found reached by a
 * client-side navigation reloads the page instead of showing.
 */
export default function ArtistNotFound() {
  return (
    <ReloadBeforeNotFound>
      <NotFound />
    </ReloadBeforeNotFound>
  )
}
