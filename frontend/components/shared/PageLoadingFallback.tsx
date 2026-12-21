import { Loader2 } from 'lucide-react'

/**
 * The spinner a route shows while its body streams, for routes that have no
 * loading state of their own.
 *
 * Its markup is the entity pages' loading fallback exactly (the venue and
 * artist pages' centred spinner in a `min-h-[60vh]` box), so a navigation into
 * any route waits the same way. Changing it here without changing those, or
 * the reverse, gives the site two spinners.
 */
export function PageLoadingFallback() {
  return (
    <div className="flex min-h-[60vh] items-center justify-center">
      <Loader2 className="h-8 w-8 animate-spin text-muted-foreground" />
    </div>
  )
}
