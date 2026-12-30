'use client'

import { QueryClientProvider } from '@tanstack/react-query'
import { NuqsAdapter } from 'nuqs/adapters/next/app'
import { getQueryClient } from '@/lib/queryClient'
import { AuthProvider } from '@/lib/context/AuthContext'
import { SessionRenewal } from '@/features/auth/components/SessionRenewal'
import { PendingActionTrip } from './PendingActionTrip'
// PSY-961: app-level Create-collection drawer, openable from any surface
// (the /collections button + the AddToCollectionButton "Create … with
// {entity}" CTA). Its heavy form is lazy-loaded inside the provider, so this
// import only adds the Sheet shell + context to the root chunk.
import { CreateCollectionDrawerProvider } from '@/features/collections/components/CreateCollectionDrawer'

interface ProvidersProps {
    children: React.ReactNode
}

/**
 * Session-independent providers: URL search-param plumbing and the TanStack
 * Query cache. Everything mounted here must work before the viewer's profile
 * is known, because this sits ABOVE the `<HydrationBoundary>` that seeds the
 * profile cache.
 *
 * Deliberately does NOT mount `AuthProvider` — see `<SessionProviders>`.
 */
export function Providers({ children }: ProvidersProps) {
    const queryClient = getQueryClient()

    return (
        // NuqsAdapter provides the URL-update mechanism for `useQueryState`
        // (the App Router adapter). Outermost so every search-param consumer in
        // the tree — the shows/venues/artists/explore filter surfaces — sits
        // under it.
        //
        // The `nuqs` floor in package.json is a correctness floor, not a
        // compatibility one: below 2.10.1, `useQueryState` can be left serving
        // a stale value for the life of the page once React discards the
        // concurrent render that first read new search params, which is what a
        // `<Link>` navigation carrying only a search param produces. Every
        // pager whose links are real hrefs reads its page number through this
        // adapter, so the floor is what makes those links work at all.
        <NuqsAdapter>
            <QueryClientProvider client={queryClient}>
                {children}
            </QueryClientProvider>
        </NuqsAdapter>
    )
}

/**
 * Providers that read the viewer's profile out of the query cache. Mounted by
 * `<AuthHydrator>` below its `<HydrationBoundary>` — see that file for why the
 * order is load-bearing. Do not hoist these into `<Providers>`.
 *
 * `app/global-not-found.tsx` mounts them with no seed: that document is
 * prerendered once for everyone and may not read the session, so wrapping it in
 * `<AuthHydrator>` would leave it blank on Vercel.
 *
 * `CreateCollectionDrawerProvider` belongs here, not above, because the form it
 * hosts calls `useAuthContext()`; higher up it would throw "useAuthContext must
 * be used within an AuthProvider" the first time a viewer opened the drawer.
 */
export function SessionProviders({ children }: ProvidersProps) {
    return (
        <AuthProvider>
            {/* Not a provider: the once-per-load session renewal lives here
                because it needs the seeded profile and must mount once. */}
            <SessionRenewal />
            {/* Not a provider either: it must see every page, once. */}
            <PendingActionTrip />
            <CreateCollectionDrawerProvider>
                {children}
            </CreateCollectionDrawerProvider>
        </AuthProvider>
    )
}
