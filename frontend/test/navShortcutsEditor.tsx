import type { ReactElement, ReactNode } from 'react'
import { QueryClient, QueryClientProvider, skipToken, useQuery } from '@tanstack/react-query'
import { render } from '@testing-library/react'
import { queryKeys } from '@/lib/queryClient'
import type { NavShortcutsDocument } from '@/components/layout/nav/navShortcuts'

// Shared by the bar editor suites. Each of them mocks three modules:
//
//   vi.mock('@/features/auth/hooks/useAuth', async () => ({
//     useProfile: (await import('@/test/navShortcutsEditor')).useCachedProfile,
//   }))
//   vi.mock('@/lib/context/AuthContext', async () => ({
//     useAuthContext: (await import('@/test/navShortcutsEditor')).useEditorViewer,
//   }))
//   and `apiRequest` of '@/lib/api'.

/** The account the cached profile names, as the auth context spells an id. */
const VIEWER_ID = '7'

/** The auth context of the settled signed-in viewer the cached profile names. */
export function useEditorViewer() {
  return { user: { id: VIEWER_ID }, authStatus: 'authenticated' as const }
}

/**
 * `useProfile` for an editor suite: the profile as the cache holds it, and
 * nothing fetched. An editor saves by writing that cache entry first, so a
 * suite sees a change the way the app shows it, and sees a failed save put
 * the bar back.
 */
export function useCachedProfile() {
  return useQuery<unknown>({ queryKey: queryKeys.auth.profile, queryFn: skipToken })
}

/** A client holding the profile of an account that stores `stored`. `undefined` leaves the profile unread. */
export function clientStoring(stored: NavShortcutsDocument | null | undefined): QueryClient {
  // Not the shared test client: its gcTime of 0 collects the profile entry
  // the moment a save cancels the profile query.
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  if (stored !== undefined) {
    client.setQueryData(queryKeys.auth.profile, {
      success: true,
      user: { id: Number(VIEWER_ID), preferences: { nav_shortcuts: stored } },
    })
  }
  return client
}

/** A wrapper that gives what it renders `client`. A wrapper, so a rerender keeps the client. */
export function withClient(client: QueryClient) {
  return function ClientProvider({ children }: { children: ReactNode }) {
    return <QueryClientProvider client={client}>{children}</QueryClientProvider>
  }
}

/** Render an editor for an account that stores `stored`. */
export function renderEditor(ui: ReactElement, stored: NavShortcutsDocument | null | undefined) {
  const client = clientStoring(stored)
  return { client, ...render(ui, { wrapper: withClient(client) }) }
}

/** The document the profile cache holds now. */
export function cachedShortcuts(client: QueryClient): unknown {
  const profile = client.getQueryData(queryKeys.auth.profile) as
    | { user?: { preferences?: { nav_shortcuts?: unknown } } }
    | undefined
  return profile?.user?.preferences?.nav_shortcuts
}

/** One request to the shortcuts endpoint, as a suite's `apiRequest` mock saw it. */
export interface SavedRequest {
  method: string
  document: unknown
}

/** The requests a suite's `apiRequest` mock has seen, oldest first. */
export function savedRequests(apiRequest: { mock: { calls: unknown[][] } }): SavedRequest[] {
  return apiRequest.mock.calls.map(([, options]) => {
    const { method, body } = options as { method: string; body?: string }
    return { method, document: body === undefined ? undefined : JSON.parse(body) }
  })
}

/** An `apiRequest` that answers as the endpoint does: a PUT echoes the stored document, a DELETE stores none. */
export async function answerAsServer(_endpoint: string, options: { method: string; body?: string }) {
  return {
    success: true,
    message: 'ok',
    ...(options.method === 'PUT' ? { nav_shortcuts: JSON.parse(options.body ?? 'null') } : {}),
  }
}
