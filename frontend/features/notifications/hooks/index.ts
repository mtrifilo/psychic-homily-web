'use client'

/**
 * Notification Filter Hooks
 *
 * TanStack Query hooks for notification filter CRUD, quick-create, and filter checking.
 */

import {
  useQuery,
  useInfiniteQuery,
  useMutation,
  useQueryClient,
  keepPreviousData,
  type InfiniteData,
} from '@tanstack/react-query'
import { apiRequest, API_BASE_URL } from '@/lib/api'
import { useAuthContext } from '@/lib/context/AuthContext'
import { queryKeys } from '@/lib/queryClient'
import { uniqueById } from '@/lib/pagedList'
import { refetchAfterMutation } from '@/lib/refetchAfterMutation'
import type {
  NotificationFilter,
  CreateFilterInput,
  UpdateFilterInput,
  NotifyEntityType,
  NotificationListResponse,
  MarkReadResponse,
} from '../types'
import {
  FILTER_SOURCE_MANAGED,
  normalizeNotificationDeepLinks,
} from '../types'
import { NOTIFICATION_LOG_KEY } from '../queryKeys'

// ──────────────────────────────────────────────
// API endpoints (not in central API_ENDPOINTS yet)
// ──────────────────────────────────────────────

const FILTER_ENDPOINTS = {
  LIST: `${API_BASE_URL}/me/notification-filters`,
  CREATE: `${API_BASE_URL}/me/notification-filters`,
  UPDATE: (id: number) => `${API_BASE_URL}/me/notification-filters/${id}`,
  DELETE: (id: number) => `${API_BASE_URL}/me/notification-filters/${id}`,
  QUICK: `${API_BASE_URL}/me/notification-filters/quick`,
}

const NOTIFICATION_ENDPOINTS = {
  LIST: `${API_BASE_URL}/me/notifications`,
  MARK_READ: `${API_BASE_URL}/me/notifications/mark-read`,
}

// ──────────────────────────────────────────────
// Queries
// ──────────────────────────────────────────────

/** Fetch all notification filters for the current user */
export function useNotificationFilters() {
  // PSY-477: gate on auth so anonymous visitors of public entity pages
  // (artist / venue / label / festival, via NotifyMeButton →
  // useNotificationFilterCheck → this hook) don't fire a 401'd request.
  // FilterList on the notification settings page is behind auth anyway,
  // so this is strictly a no-op there.
  const { isAuthenticated } = useAuthContext()
  return useQuery({
    queryKey: queryKeys.notificationFilters.all,
    queryFn: () =>
      apiRequest<{ filters: NotificationFilter[] }>(FILTER_ENDPOINTS.LIST),
    staleTime: 5 * 60 * 1000,
    placeholderData: keepPreviousData,
    enabled: isAuthenticated,
  })
}

/**
 * Check if the current user has an active *managed* notification filter
 * for a specific entity (artist/venue/label/tag). Settings-authored /
 * compound filters are ignored so NotifyMeButton never deletes them
 * (PSY-1467).
 */
export function useNotificationFilterCheck(
  entityType: NotifyEntityType,
  entityId: number
) {
  const { data, ...rest } = useNotificationFilters()

  const matchingFilter = data?.filters?.find(filter => {
    if (!filter.is_active) return false
    if (filter.source !== FILTER_SOURCE_MANAGED) return false
    if (!isManagedQuickShape(filter, entityType, entityId)) return false
    return true
  })

  return {
    ...rest,
    data: matchingFilter,
    hasFilter: !!matchingFilter,
  }
}

/** True when filter is a single-entity managed quick subscription for entityId. */
function isManagedQuickShape(
  filter: NotificationFilter,
  entityType: NotifyEntityType,
  entityId: number
): boolean {
  const empty = (ids?: number[] | null) => !ids || ids.length === 0
  const only = (ids?: number[] | null) =>
    !!ids && ids.length === 1 && ids[0] === entityId

  if (filter.exclude_tag_ids?.length) return false
  if (filter.cities?.length) return false
  if (filter.price_max_cents != null) return false

  switch (entityType) {
    case 'artist':
      return (
        only(filter.artist_ids) &&
        empty(filter.venue_ids) &&
        empty(filter.label_ids) &&
        empty(filter.tag_ids)
      )
    case 'venue':
      return (
        only(filter.venue_ids) &&
        empty(filter.artist_ids) &&
        empty(filter.label_ids) &&
        empty(filter.tag_ids)
      )
    case 'label':
      return (
        only(filter.label_ids) &&
        empty(filter.artist_ids) &&
        empty(filter.venue_ids) &&
        empty(filter.tag_ids)
      )
    case 'tag':
      return (
        only(filter.tag_ids) &&
        empty(filter.artist_ids) &&
        empty(filter.venue_ids) &&
        empty(filter.label_ids)
      )
    default:
      return false
  }
}

// ──────────────────────────────────────────────
// Mutations
// ──────────────────────────────────────────────

/** Create a new notification filter */
export function useCreateFilter() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (input: CreateFilterInput) =>
      apiRequest<NotificationFilter>(FILTER_ENDPOINTS.CREATE, {
        method: 'POST',
        body: JSON.stringify(input),
      }),
    onSuccess: () => {
      void refetchAfterMutation(queryClient, queryKeys.notificationFilters.all)
    },
  })
}

/** Update an existing notification filter */
export function useUpdateFilter() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({ id, ...input }: UpdateFilterInput & { id: number }) =>
      apiRequest<NotificationFilter>(FILTER_ENDPOINTS.UPDATE(id), {
        method: 'PATCH',
        body: JSON.stringify(input),
      }),
    onSuccess: () => {
      void refetchAfterMutation(queryClient, queryKeys.notificationFilters.all)
    },
  })
}

/** Delete a notification filter */
export function useDeleteFilter() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (id: number) =>
      apiRequest<void>(FILTER_ENDPOINTS.DELETE(id), {
        method: 'DELETE',
      }),
    onSuccess: () => {
      void refetchAfterMutation(queryClient, queryKeys.notificationFilters.all)
    },
  })
}

/** Quick-create a notification filter from an entity shortcut */
export function useQuickCreateFilter() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({
      entityType,
      entityId,
    }: {
      entityType: NotifyEntityType
      entityId: number
    }) =>
      apiRequest<NotificationFilter>(FILTER_ENDPOINTS.QUICK, {
        method: 'POST',
        body: JSON.stringify({
          entity_type: entityType,
          entity_id: entityId,
        }),
      }),
    onSuccess: () => {
      void refetchAfterMutation(queryClient, queryKeys.notificationFilters.all)
    },
  })
}

// ──────────────────────────────────────────────
// Inbox: notification log query + mark-read mutation (PSY-595)
// ──────────────────────────────────────────────

/**
 * The default page size, and therefore the ONE cache entry the bell popover
 * and every unread-count consumer share — the query key is parameterized by
 * {limit, offset}, so asking for a different limit opens a second request.
 * It is `useUserNotifications`' default precisely so the lazy call is also
 * the correct one; don't inline the number at a call site.
 */
export const NOTIFICATION_LOG_SHARED_LIMIT = 10

/** Stable `select` for useUserNotifications — see normalizeNotificationDeepLinks. */
function selectNormalizedNotifications(
  data: NotificationListResponse
): NotificationListResponse {
  return {
    ...data,
    notifications: data.notifications.map(normalizeNotificationDeepLinks),
  }
}

/**
 * Fetch the current user's notification log (bell + inbox).
 *
 * Gated on `isAuthenticated` so anonymous visitors don't fire a 401.
 * Polled every 60s while the page is in focus so the bell badge can pick
 * up new comment replies / mentions without a manual refresh. Stale time
 * matches the poll interval so a TopBar mount inside the window reuses
 * the cached payload.
 *
 * `limit` DEFAULTS to the shared entry deliberately: the key is
 * parameterized by {limit, offset}, so a caller that just wants "the
 * notifications" lands on the entry the bell and the mobile badge already
 * subscribe to, instead of silently opening a second poll forever. The inbox
 * page reads its own paged entry, `useNotificationInbox`.
 */
export function useUserNotifications(params?: { limit?: number; offset?: number }) {
  const { isAuthenticated } = useAuthContext()
  const limit = params?.limit ?? NOTIFICATION_LOG_SHARED_LIMIT
  const offset = params?.offset ?? 0
  const url = `${NOTIFICATION_ENDPOINTS.LIST}?limit=${limit}&offset=${offset}`

  return useQuery({
    queryKey: [...NOTIFICATION_LOG_KEY, { limit, offset }] as const,
    queryFn: () => apiRequest<NotificationListResponse>(url),
    // Deep links arrive as absolute URLs; reduce them to app paths so row
    // clicks stay client-side navigations (see normalizeNotificationDeepLinks).
    // Module-scope fn = stable select ref.
    select: selectNormalizedNotifications,
    enabled: isAuthenticated,
    staleTime: 60 * 1000,
    refetchInterval: 60 * 1000,
    refetchOnWindowFocus: true,
    placeholderData: keepPreviousData,
  })
}

/** Rows the inbox page opens with, and adds with each "Load more". */
export const NOTIFICATION_INBOX_PAGE_SIZE = 50

/**
 * The loaded pages as one list. A row that arrives between two page reads
 * moves the later ones down, so a page can repeat a row the one before it
 * brought. The unread count is the whole inbox's; the last page was read last.
 */
function selectInbox({ pages }: InfiniteData<NotificationListResponse>): NotificationListResponse {
  return {
    notifications: uniqueById(pages.map(page => page.notifications)).map(normalizeNotificationDeepLinks),
    unread_count: pages.at(-1)?.unread_count ?? 0,
  }
}

/**
 * The notification log a page at a time, for the inbox page. The poll and
 * mark-read (which invalidates the log prefix this key sits under) read every
 * loaded page again, so unread state stays right on the older rows too.
 */
export function useNotificationInbox() {
  const { isAuthenticated } = useAuthContext()
  const limit = NOTIFICATION_INBOX_PAGE_SIZE

  return useInfiniteQuery({
    queryKey: [...NOTIFICATION_LOG_KEY, 'inbox', { limit }] as const,
    queryFn: ({ pageParam }) =>
      apiRequest<NotificationListResponse>(
        `${NOTIFICATION_ENDPOINTS.LIST}?limit=${limit}&offset=${pageParam}`
      ),
    initialPageParam: 0,
    getNextPageParam: (lastPage, _pages, lastOffset) =>
      lastPage.has_more ? lastOffset + limit : undefined,
    select: selectInbox,
    enabled: isAuthenticated,
    staleTime: 60 * 1000,
    refetchInterval: 60 * 1000,
    refetchOnWindowFocus: true,
  })
}

/**
 * The current user's unread-notification count, for badge surfaces that want
 * the number without the log itself (the mobile Account tab + its sheet's
 * Notifications row, PSY-1819).
 *
 * Reads the SAME cache entry as the header bell, so for a signed-in viewer it
 * is a second subscriber to a query that already exists rather than a new
 * request — the bell stays mounted at every width (TopBar.tsx hides its
 * cluster with CSS below `sm`, it does not unmount). That is another
 * component's mount tree, so treat it as the cheap case, not a guarantee: if
 * the bell ever stops mounting on phones this hook simply becomes the query's
 * owner. Still correct, no longer free.
 *
 * Anonymous visitors and the auth-hydration window both read 0 — the query is
 * disabled, so a badge keyed off this never renders before auth settles.
 */
export function useUnreadNotificationCount(): number {
  const { data } = useUserNotifications({ limit: NOTIFICATION_LOG_SHARED_LIMIT })
  return data?.unread_count ?? 0
}

/**
 * Mark notifications read.
 *
 *   - With no `ids` (or empty array), marks ALL of the user's unread.
 *   - Otherwise marks only the listed rows (server-side guarded by user_id).
 *
 * Invalidates every `notifications/log` cache entry on success so the bell
 * popover + inbox page both update without a manual refetch.
 */
export function useMarkNotificationsRead() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (ids?: number[]) =>
      apiRequest<MarkReadResponse>(NOTIFICATION_ENDPOINTS.MARK_READ, {
        method: 'POST',
        body: JSON.stringify({ ids: ids ?? [] }),
        // The tap that marks a row read also opens its page. The browser
        // finishes a keepalive request after a reload, a closed tab or a full
        // page load, and cancels any other.
        keepalive: true,
      }),
    onSuccess: () => {
      void refetchAfterMutation(queryClient, NOTIFICATION_LOG_KEY)
    },
  })
}
