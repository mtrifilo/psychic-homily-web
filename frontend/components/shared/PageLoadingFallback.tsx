import { Loader2 } from 'lucide-react'

/**
 * The spinner a route body shows while it streams: the same markup as the
 * entity pages' own loading fallbacks, so every page waits the same way.
 */
export function PageLoadingFallback() {
  return (
    <div className="flex min-h-[60vh] items-center justify-center">
      <Loader2 className="h-8 w-8 animate-spin text-muted-foreground" />
    </div>
  )
}
