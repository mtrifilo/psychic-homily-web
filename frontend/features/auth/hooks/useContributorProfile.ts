'use client'

/**
 * Contributor Profile Hooks
 *
 * TanStack Query hooks for contributor profile operations:
 * public profiles, own profile, contributions, privacy settings,
 * and custom profile sections.
 */

import {
  useInfiniteQuery,
  useQuery,
  useMutation,
  useQueryClient,
} from '@tanstack/react-query'
import { apiRequest, API_ENDPOINTS } from '@/lib/api'
import { queryKeys } from '@/lib/queryClient'
import { getErrorStatus } from '@/lib/errors'
import { EXPANDED_PAGE_SIZE, nextPageOffset } from '@/lib/pagedList'
import { refetchAfterMutation } from '@/lib/refetchAfterMutation'
import type {
  PublicProfileResponse,
  ContributionsResponse,
  ProfileSectionsResponse,
  ProfileSectionResponse,
  CreateSectionInput,
  UpdateSectionInput,
  UpdateVisibilityInput,
  UpdatePrivacyInput,
  ActivityHeatmapResponse,
  PercentileRankings,
  ProfileFollowingType,
  UserFollowingByType,
  UserFieldNotesResponse,
  AdvancementProgress,
} from '../types'

// ============================================================================
// Public Profile Queries
// ============================================================================

/**
 * Hook to fetch a public contributor profile by username
 */
export function usePublicProfile(username: string) {
  return useQuery({
    queryKey: queryKeys.contributor.profile(username),
    queryFn: async (): Promise<PublicProfileResponse> => {
      return apiRequest<PublicProfileResponse>(
        API_ENDPOINTS.USERS.PROFILE(username),
        { method: 'GET' }
      )
    },
    enabled: Boolean(username),
    staleTime: 5 * 60 * 1000,
  })
}

interface UsePublicContributionsOptions {
  limit?: number
  offset?: number
  entity_type?: string
}

/**
 * Hook to fetch a user's public contribution history
 */
export function usePublicContributions(
  username: string,
  options: UsePublicContributionsOptions = {}
) {
  const { limit = 20, offset = 0, entity_type } = options

  const params = new URLSearchParams()
  params.set('limit', String(limit))
  params.set('offset', String(offset))
  if (entity_type) params.set('entity_type', entity_type)

  const endpoint = `${API_ENDPOINTS.USERS.CONTRIBUTIONS(username)}?${params.toString()}`

  return useQuery({
    queryKey: queryKeys.contributor.contributions(username),
    queryFn: async (): Promise<ContributionsResponse> => {
      return apiRequest<ContributionsResponse>(endpoint, { method: 'GET' })
    },
    enabled: Boolean(username),
    staleTime: 5 * 60 * 1000,
  })
}

/**
 * Hook to fetch a user's activity heatmap (daily contribution counts for last 365 days)
 */
export function useActivityHeatmap(username: string) {
  return useQuery({
    queryKey: queryKeys.contributor.activityHeatmap(username),
    queryFn: async (): Promise<ActivityHeatmapResponse> => {
      return apiRequest<ActivityHeatmapResponse>(
        API_ENDPOINTS.USERS.ACTIVITY_HEATMAP(username),
        { method: 'GET' }
      )
    },
    enabled: Boolean(username),
    staleTime: 10 * 60 * 1000, // 10 minutes — heatmap data doesn't change often
  })
}

/**
 * Hook to fetch a user's percentile rankings by username
 */
export function usePercentileRankings(username: string) {
  return useQuery({
    queryKey: queryKeys.contributor.rankings(username),
    queryFn: async (): Promise<PercentileRankings> => {
      return apiRequest<PercentileRankings>(
        API_ENDPOINTS.USERS.RANKINGS(username),
        { method: 'GET' }
      )
    },
    enabled: Boolean(username),
    staleTime: 5 * 60 * 1000,
    retry: false, // Don't retry on 404 (rankings not available)
  })
}

// ============================================================================
// Public Profile List Queries (PSY-1046 endpoints, consumed by PSY-1045)
//
// All three are privacy-gated server-side: `hidden` → 404 (retry disabled so
// the section can render its gated state immediately), `count_only` → total
// with an empty list, owner always gets the full list.
// ============================================================================

/** Names per entity type before "Show all N". */
const PROFILE_FOLLOWING_SUMMARY_NAMES = 10

function fetchFollowingByType(
  username: string,
  query: { type: 'all' | ProfileFollowingType; limit: number; offset: number }
): Promise<UserFollowingByType> {
  const params = new URLSearchParams({
    type: query.type,
    limit: String(query.limit),
    offset: String(query.offset),
  })
  return apiRequest<UserFollowingByType>(
    `${API_ENDPOINTS.USERS.FOLLOWING_BY_TYPE(username)}?${params.toString()}`,
    { method: 'GET' }
  )
}

/**
 * What a user follows, by entity type: the most recently followed
 * `PROFILE_FOLLOWING_SUMMARY_NAMES` of each and each type's total.
 */
export function useUserFollowingSummary(username: string) {
  return useQuery({
    queryKey: queryKeys.contributor.followingSummary(username),
    queryFn: () =>
      fetchFollowingByType(username, {
        type: 'all',
        limit: PROFILE_FOLLOWING_SUMMARY_NAMES,
        offset: 0,
      }),
    enabled: Boolean(username),
    staleTime: 5 * 60 * 1000,
    retry: false, // 404 = hidden by privacy settings — don't hammer it
  })
}

/**
 * One entity type opened in place, `EXPANDED_PAGE_SIZE` names a page.
 *
 * An answer without the type means the summary on screen is out of date: the
 * member has since hidden the names, or unfollowed the last of them. The read
 * then fails rather than showing an empty list, and the summary is read again.
 */
export function useUserFollowingExpanded(
  username: string,
  type: ProfileFollowingType,
  enabled: boolean
) {
  const queryClient = useQueryClient()
  const refreshSummary = () =>
    void queryClient.invalidateQueries({
      queryKey: queryKeys.contributor.followingSummary(username),
    })

  return useInfiniteQuery({
    queryKey: queryKeys.contributor.followingExpanded(username, type),
    queryFn: async ({ pageParam }) => {
      let body: UserFollowingByType
      try {
        body = await fetchFollowingByType(username, {
          type,
          limit: EXPANDED_PAGE_SIZE,
          offset: pageParam,
        })
      } catch (error) {
        if (getErrorStatus(error) === 404) refreshSummary()
        throw error
      }
      const group = body.types?.[0]
      if (!group) {
        refreshSummary()
        throw new Error(`No ${type} names to open`)
      }
      return { following: group.following ?? [], total: group.total }
    },
    initialPageParam: 0,
    getNextPageParam: (lastPage, _pages, lastOffset) =>
      nextPageOffset(lastOffset, lastPage.total),
    enabled: enabled && Boolean(username),
    // Always read again on opening: a cached list may be older than the
    // summary it takes the place of.
    staleTime: 0,
    retry: false,
  })
}

interface UsePaginationOptions {
  limit?: number
  offset?: number
}

/**
 * Hook to fetch the visible field notes a user has written (show
 * title/slug enriched), newest first.
 */
export function useUserFieldNotes(
  username: string,
  options: UsePaginationOptions = {}
) {
  const { limit = 20, offset = 0 } = options

  const params = new URLSearchParams()
  params.set('limit', String(limit))
  params.set('offset', String(offset))

  return useQuery({
    queryKey: queryKeys.contributor.fieldNotes(username),
    queryFn: async (): Promise<UserFieldNotesResponse> => {
      return apiRequest<UserFieldNotesResponse>(
        `${API_ENDPOINTS.USERS.FIELD_NOTES(username)}?${params.toString()}`,
        { method: 'GET' }
      )
    },
    enabled: Boolean(username),
    staleTime: 5 * 60 * 1000,
    retry: false,
  })
}

// ============================================================================
// Own Profile Queries
// ============================================================================

/**
 * Hook to fetch the authenticated user's contributor profile
 */
export function useOwnContributorProfile() {
  return useQuery({
    queryKey: queryKeys.contributor.ownProfile,
    queryFn: async (): Promise<PublicProfileResponse> => {
      return apiRequest<PublicProfileResponse>(
        API_ENDPOINTS.CONTRIBUTOR.OWN_PROFILE,
        { method: 'GET' }
      )
    },
    staleTime: 5 * 60 * 1000,
  })
}

interface UseOwnContributionsOptions {
  limit?: number
  offset?: number
  entity_type?: string
}

/**
 * Hook to fetch the authenticated user's contribution history
 */
export function useOwnContributions(
  options: UseOwnContributionsOptions = {}
) {
  const { limit = 20, offset = 0, entity_type } = options

  const params = new URLSearchParams()
  params.set('limit', String(limit))
  params.set('offset', String(offset))
  if (entity_type) params.set('entity_type', entity_type)

  const endpoint = `${API_ENDPOINTS.CONTRIBUTOR.OWN_CONTRIBUTIONS}?${params.toString()}`

  return useQuery({
    queryKey: queryKeys.contributor.ownContributions,
    queryFn: async (): Promise<ContributionsResponse> => {
      return apiRequest<ContributionsResponse>(endpoint, { method: 'GET' })
    },
    staleTime: 5 * 60 * 1000,
  })
}

// ============================================================================
// Own Sections Queries
// ============================================================================

/**
 * Hook to fetch the authenticated user's profile sections
 */
export function useOwnSections() {
  return useQuery({
    queryKey: queryKeys.contributor.ownSections,
    queryFn: async (): Promise<ProfileSectionsResponse> => {
      return apiRequest<ProfileSectionsResponse>(
        API_ENDPOINTS.CONTRIBUTOR.OWN_SECTIONS,
        { method: 'GET' }
      )
    },
    staleTime: 5 * 60 * 1000,
  })
}

/**
 * Hook to fetch the authenticated user's next-tier advancement progress
 * (PSY-1087). Drives the board-H progress bar on TierAdvancementCard.
 */
export function useAdvancementProgress(enabled = true) {
  return useQuery({
    queryKey: queryKeys.contributor.advancement,
    queryFn: async (): Promise<AdvancementProgress> => {
      return apiRequest<AdvancementProgress>(
        API_ENDPOINTS.CONTRIBUTOR.ADVANCEMENT,
        { method: 'GET' }
      )
    },
    enabled,
    staleTime: 5 * 60 * 1000,
  })
}

// ============================================================================
// Mutations
// ============================================================================
//
// Each mutation refetches the contributor family root, which covers the
// viewer's own profile, sections and contributions as well as every public
// view of a profile.

/**
 * Hook to update profile visibility (public/private)
 */
export function useUpdateVisibility() {
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: async (input: UpdateVisibilityInput): Promise<PublicProfileResponse> => {
      return apiRequest<PublicProfileResponse>(
        API_ENDPOINTS.CONTRIBUTOR.VISIBILITY,
        {
          method: 'PATCH',
          body: JSON.stringify(input),
        }
      )
    },
    onSuccess: () => {
      void refetchAfterMutation(queryClient, queryKeys.contributor.all)
    },
  })
}

/**
 * Hook to update granular privacy settings
 */
export function useUpdatePrivacy() {
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: async (input: UpdatePrivacyInput): Promise<PublicProfileResponse> => {
      return apiRequest<PublicProfileResponse>(
        API_ENDPOINTS.CONTRIBUTOR.PRIVACY,
        {
          method: 'PATCH',
          body: JSON.stringify(input),
        }
      )
    },
    onSuccess: () => {
      void refetchAfterMutation(queryClient, queryKeys.contributor.all)
    },
  })
}

/**
 * Hook to create a new profile section
 */
export function useCreateSection() {
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: async (input: CreateSectionInput): Promise<ProfileSectionResponse> => {
      return apiRequest<ProfileSectionResponse>(
        API_ENDPOINTS.CONTRIBUTOR.OWN_SECTIONS,
        {
          method: 'POST',
          body: JSON.stringify(input),
        }
      )
    },
    onSuccess: () => {
      void refetchAfterMutation(queryClient, queryKeys.contributor.all)
    },
  })
}

/**
 * Hook to update an existing profile section
 */
export function useUpdateSection() {
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: async ({
      sectionId,
      data,
    }: {
      sectionId: number
      data: UpdateSectionInput
    }): Promise<ProfileSectionResponse> => {
      return apiRequest<ProfileSectionResponse>(
        API_ENDPOINTS.CONTRIBUTOR.SECTION(sectionId),
        {
          method: 'PUT',
          body: JSON.stringify(data),
        }
      )
    },
    onSuccess: () => {
      void refetchAfterMutation(queryClient, queryKeys.contributor.all)
    },
  })
}

/**
 * Hook to delete a profile section
 */
export function useDeleteSection() {
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: async (sectionId: number): Promise<void> => {
      return apiRequest<void>(
        API_ENDPOINTS.CONTRIBUTOR.SECTION(sectionId),
        { method: 'DELETE' }
      )
    },
    onSuccess: () => {
      void refetchAfterMutation(queryClient, queryKeys.contributor.all)
    },
  })
}
