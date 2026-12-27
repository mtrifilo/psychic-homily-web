'use client'

/**
 * Tag Hooks
 *
 * TanStack Query hooks for tag browsing, entity tagging, and tag voting.
 */

import { useQuery, useMutation, useQueryClient, keepPreviousData, type QueryClient } from '@tanstack/react-query'
import { apiRequest, API_ENDPOINTS } from '@/lib/api'
import { getErrorStatus } from '@/lib/errors'
import { queryKeys } from '@/lib/queryClient'
import { refetchAfterMutation } from '@/lib/refetchAfterMutation'
import { buildCitiesParam } from '@/components/filters/cityParams'
import type { CityState } from '@/components/filters'
import type {
  TagDetailResponse,
  TagEnrichedDetailResponse,
  TagListResponse,
  TagSearchResponse,
  EntityTagsResponse,
  EntityTag,
  TagEntitiesResponse,
  TagIntersectionResponse,
} from '../types'

// ──────────────────────────────────────────────
// Queries
// ──────────────────────────────────────────────

interface UseTagsParams {
  category?: string
  search?: string
  parent_id?: number
  sort?: string
  limit?: number
  offset?: number
  /**
   * Scope per-tag `usage_count` to a single entity type (PSY-484). When set,
   * each tag in the response reports the number of `entity_tags` rows for
   * that tag *and* this entity type — not the global cross-entity total.
   * Used by the browse-page tag facet so the chip on `/venues` shows
   * "punk N (venues only)" instead of the global N+M+… that misleads users
   * into clicking chips that produce zero results. The `/tags` browse page
   * omits this param to keep the global count. `show` counts approved upcoming
   * shows billing a tagged artist, so it does not fit a surface that lists past
   * shows.
   */
  entity_type?: string
  /**
   * Scope the show facet count to the active /shows city filter (PSY-982).
   * Honoured by the backend only when `entity_type === 'show'`. Wired so the
   * facet count matches the city-filtered shows list — a tag with no shows in
   * the selected city reports 0 and its chip is disabled rather than
   * dead-ending at "0 shows matching <tag>". Omit (or pass empty) for the
   * global, city-agnostic count.
   */
  cities?: CityState[]
}

/** Fetch tags list with optional filters */
export function useTags(params?: UseTagsParams) {
  const searchParams = new URLSearchParams()
  if (params?.category) searchParams.set('category', params.category)
  if (params?.search) searchParams.set('search', params.search)
  if (params?.parent_id) searchParams.set('parent_id', String(params.parent_id))
  if (params?.sort) searchParams.set('sort', params.sort)
  if (params?.limit) searchParams.set('limit', String(params.limit))
  if (params?.offset) searchParams.set('offset', String(params.offset))
  if (params?.entity_type) searchParams.set('entity_type', params.entity_type)
  if (params?.cities && params.cities.length > 0) {
    searchParams.set('cities', buildCitiesParam(params.cities))
  }

  const queryString = searchParams.toString()
  const url = queryString
    ? `${API_ENDPOINTS.TAGS.LIST}?${queryString}`
    : API_ENDPOINTS.TAGS.LIST

  return useQuery({
    queryKey: queryKeys.tags.list(params as Record<string, unknown> | undefined),
    queryFn: () => apiRequest<TagListResponse>(url),
    staleTime: 5 * 60 * 1000,
    placeholderData: keepPreviousData,
  })
}

/** Search tags for autocomplete (debounced, enabled when query length >= 2) */
export function useSearchTags(query: string, limit?: number, category?: string) {
  const searchParams = new URLSearchParams()
  searchParams.set('q', query)
  if (limit) searchParams.set('limit', String(limit))
  if (category) searchParams.set('category', category)

  const url = `${API_ENDPOINTS.TAGS.SEARCH}?${searchParams.toString()}`

  return useQuery({
    queryKey: queryKeys.tags.search(query, category),
    queryFn: () => apiRequest<TagSearchResponse>(url),
    enabled: query.length >= 2,
    staleTime: 30 * 1000,
  })
}

/** Fetch a single tag by ID or slug */
export function useTag(idOrSlug: string | number, options?: { enabled?: boolean }) {
  return useQuery({
    queryKey: queryKeys.tags.detail(idOrSlug),
    queryFn: () =>
      apiRequest<TagDetailResponse>(API_ENDPOINTS.TAGS.GET(idOrSlug)),
    enabled: options?.enabled ?? true,
    staleTime: 5 * 60 * 1000,
  })
}

/**
 * Fetch the enriched tag detail (description_html, parent, children,
 * usage_breakdown, top_contributors, created_by, related_tags).
 * Used by the tag detail page. Prefer `useTag` for lightweight lookups.
 */
export function useTagDetail(idOrSlug: string | number, options?: { enabled?: boolean }) {
  return useQuery({
    queryKey: queryKeys.tags.enrichedDetail(idOrSlug),
    queryFn: () =>
      apiRequest<TagEnrichedDetailResponse>(API_ENDPOINTS.TAGS.DETAIL(idOrSlug)),
    enabled: options?.enabled ?? true,
    staleTime: 5 * 60 * 1000,
  })
}

/** Fetch tags on an entity */
export function useEntityTags(
  entityType: string,
  entityId: number,
  options?: { enabled?: boolean }
) {
  return useQuery({
    queryKey: queryKeys.tags.entityTags(entityType, entityId),
    queryFn: () =>
      apiRequest<EntityTagsResponse>(API_ENDPOINTS.ENTITY_TAGS.LIST(entityType, entityId)),
    enabled: (options?.enabled ?? true) && entityId > 0,
    staleTime: 5 * 60 * 1000,
  })
}

/** Fetch entities tagged with a given tag */
export function useTagEntities(
  idOrSlug: string | number,
  params?: { entity_type?: string; limit?: number; offset?: number },
  options?: { enabled?: boolean }
) {
  const searchParams = new URLSearchParams()
  if (params?.entity_type) searchParams.set('entity_type', params.entity_type)
  if (params?.limit) searchParams.set('limit', String(params.limit))
  if (params?.offset) searchParams.set('offset', String(params.offset))

  const queryString = searchParams.toString()
  const url = queryString
    ? `${API_ENDPOINTS.TAGS.ENTITIES(idOrSlug)}?${queryString}`
    : API_ENDPOINTS.TAGS.ENTITIES(idOrSlug)

  return useQuery({
    queryKey: queryKeys.tags.tagEntities(idOrSlug, params as Record<string, unknown> | undefined),
    queryFn: () => apiRequest<TagEntitiesResponse>(url),
    enabled: options?.enabled ?? true,
    staleTime: 5 * 60 * 1000,
    placeholderData: keepPreviousData,
  })
}

/**
 * Fetch the cross-entity tag intersection (PSY-995). Powers the rebuilt
 * /tags/{slug} detail page's grouped sections — one tag for the single-tag
 * detail, 2+ for the "+ add a tag" pivot. Returns per-type groups (count +
 * preview) so each section renders its top-N dense rows + a "show all N" link.
 *
 * `enabled` gates the request: the detail page passes `enabled` only once the
 * tag's slug is known and usage_count > 0, so a brand-new / unused tag doesn't
 * fire an intersection query that would 400 (unknown slug) or return all zeros.
 */
export function useTagIntersection(
  slugs: string[],
  params?: { tagMatch?: 'all' | 'any'; previewLimit?: number },
  options?: { enabled?: boolean }
) {
  const tagMatch = params?.tagMatch ?? 'all'
  const previewLimit = params?.previewLimit

  const searchParams = new URLSearchParams()
  searchParams.set('tags', slugs.join(','))
  if (tagMatch !== 'all') searchParams.set('tag_match', tagMatch)
  if (previewLimit) searchParams.set('preview_limit', String(previewLimit))

  const url = `${API_ENDPOINTS.TAGS.INTERSECTION}?${searchParams.toString()}`

  return useQuery({
    queryKey: queryKeys.tags.intersection(slugs, tagMatch, previewLimit),
    queryFn: () => apiRequest<TagIntersectionResponse>(url),
    enabled: (options?.enabled ?? true) && slugs.length > 0,
    staleTime: 5 * 60 * 1000,
    placeholderData: keepPreviousData,
  })
}

// ──────────────────────────────────────────────
// Mutations
// ──────────────────────────────────────────────

/**
 * The reads an applied or removed tag changes: the tags family, which holds the
 * entity's own tags. Venue list rows and the venue city counts are tag-derived
 * (`hosts_all_ages`, the `?tags=` filter and its scoped city facet), so a venue
 * tag change also invalidates those. The venue's own detail and shows queries
 * carry no tags and are left alone.
 */
function invalidateAfterEntityTagChange(
  queryClient: QueryClient,
  entityType: string,
) {
  const venueKeys =
    entityType === 'venue'
      ? [[...queryKeys.venues.all, 'list'], queryKeys.venues.cities]
      : []
  void refetchAfterMutation(queryClient, queryKeys.tags.all, ...venueKeys)
}

/** Add a tag to an entity (creates tag inline if not found for contributor+ users) */
export function useAddTagToEntity() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({
      entityType,
      entityId,
      tag_id,
      tag_name,
      category,
    }: {
      entityType: string
      entityId: number
      tag_id?: number
      tag_name?: string
      category?: string
    }) =>
      apiRequest<void>(API_ENDPOINTS.ENTITY_TAGS.ADD(entityType, entityId), {
        method: 'POST',
        body: JSON.stringify({ tag_id, tag_name, category }),
      }),
    onSuccess: (_data, variables) =>
      invalidateAfterEntityTagChange(queryClient, variables.entityType),
  })
}

/**
 * Remove a tag from an entity.
 *
 * A 404 resolves: the tag is already off the entity, which is what the caller
 * asked for. The tag leaves the cached list on success, so it goes even when
 * the refetch behind it is slow or fails.
 */
export function useRemoveTagFromEntity() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: async ({
      entityType,
      entityId,
      tagId,
    }: {
      entityType: string
      entityId: number
      tagId: number
    }) => {
      try {
        await apiRequest<void>(
          API_ENDPOINTS.ENTITY_TAGS.REMOVE(entityType, entityId, tagId),
          { method: 'DELETE' }
        )
      } catch (error) {
        if (getErrorStatus(error) !== 404) throw error
      }
    },
    onSuccess: (_data, { entityType, entityId, tagId }) => {
      queryClient.setQueryData<EntityTagsResponse>(
        queryKeys.tags.entityTags(entityType, entityId),
        cached =>
          cached && {
            ...cached,
            tags: cached.tags.filter(tag => tag.tag_id !== tagId),
          }
      )
      invalidateAfterEntityTagChange(queryClient, entityType)
    },
    onError: (error, { entityType, entityId }) => {
      // Refused: the cached adder that offered the removal is out of date.
      if (getErrorStatus(error) !== 403) return
      void refetchAfterMutation(
        queryClient,
        queryKeys.tags.entityTags(entityType, entityId)
      )
    },
  })
}

/** Vote on a tag (with optimistic updates) */
export function useVoteOnTag() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({
      tagId,
      entityType,
      entityId,
      is_upvote,
    }: {
      tagId: number
      entityType: string
      entityId: number
      is_upvote: boolean
    }) =>
      apiRequest<void>(API_ENDPOINTS.ENTITY_TAGS.VOTE(tagId, entityType, entityId), {
        method: 'POST',
        body: JSON.stringify({ is_upvote }),
      }),
    onMutate: async ({ tagId, entityType, entityId, is_upvote }) => {
      await queryClient.cancelQueries({
        queryKey: queryKeys.tags.entityTags(entityType, entityId),
      })

      const previousData = queryClient.getQueryData<EntityTagsResponse>(
        queryKeys.tags.entityTags(entityType, entityId)
      )

      if (previousData) {
        const newVote = is_upvote ? 1 : -1
        const updatedTags = previousData.tags.map((tag: EntityTag) => {
          if (tag.tag_id !== tagId) return tag

          const oldVote = tag.user_vote ?? 0
          let upvoteDelta = 0
          let downvoteDelta = 0

          if (oldVote === 1) {
            upvoteDelta = -1
            if (newVote === -1) downvoteDelta = 1
          } else if (oldVote === -1) {
            downvoteDelta = -1
            if (newVote === 1) upvoteDelta = 1
          } else {
            if (newVote === 1) upvoteDelta = 1
            else downvoteDelta = 1
          }

          return {
            ...tag,
            user_vote: newVote,
            upvotes: tag.upvotes + upvoteDelta,
            downvotes: tag.downvotes + downvoteDelta,
          }
        })

        queryClient.setQueryData<EntityTagsResponse>(
          queryKeys.tags.entityTags(entityType, entityId),
          { ...previousData, tags: updatedTags }
        )
      }

      return { previousData }
    },
    onError: (_err, variables, context) => {
      if (context?.previousData) {
        queryClient.setQueryData(
          queryKeys.tags.entityTags(variables.entityType, variables.entityId),
          context.previousData
        )
      }
    },
    onSettled: (_data, _error, variables) => {
      void refetchAfterMutation(
        queryClient,
        queryKeys.tags.entityTags(variables.entityType, variables.entityId)
      )
    },
  })
}

/** Remove a vote from a tag (with optimistic updates) */
export function useRemoveTagVote() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({
      tagId,
      entityType,
      entityId,
    }: {
      tagId: number
      entityType: string
      entityId: number
    }) =>
      apiRequest<void>(API_ENDPOINTS.ENTITY_TAGS.VOTE(tagId, entityType, entityId), {
        method: 'DELETE',
      }),
    onMutate: async ({ tagId, entityType, entityId }) => {
      await queryClient.cancelQueries({
        queryKey: queryKeys.tags.entityTags(entityType, entityId),
      })

      const previousData = queryClient.getQueryData<EntityTagsResponse>(
        queryKeys.tags.entityTags(entityType, entityId)
      )

      if (previousData) {
        const updatedTags = previousData.tags.map((tag: EntityTag) => {
          if (tag.tag_id !== tagId) return tag

          const oldVote = tag.user_vote ?? 0
          let upvoteDelta = 0
          let downvoteDelta = 0

          if (oldVote === 1) upvoteDelta = -1
          else if (oldVote === -1) downvoteDelta = -1

          return {
            ...tag,
            user_vote: null,
            upvotes: tag.upvotes + upvoteDelta,
            downvotes: tag.downvotes + downvoteDelta,
          }
        })

        queryClient.setQueryData<EntityTagsResponse>(
          queryKeys.tags.entityTags(entityType, entityId),
          { ...previousData, tags: updatedTags }
        )
      }

      return { previousData }
    },
    onError: (_err, variables, context) => {
      if (context?.previousData) {
        queryClient.setQueryData(
          queryKeys.tags.entityTags(variables.entityType, variables.entityId),
          context.previousData
        )
      }
    },
    onSettled: (_data, _error, variables) => {
      void refetchAfterMutation(
        queryClient,
        queryKeys.tags.entityTags(variables.entityType, variables.entityId)
      )
    },
  })
}
