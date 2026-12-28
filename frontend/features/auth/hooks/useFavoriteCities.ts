'use client'

import { useMutation, useQueryClient } from '@tanstack/react-query'
import { apiRequest, API_ENDPOINTS } from '@/lib/api'
import { queryKeys, refetchSignedInProfile } from '@/lib/queryClient'
import { readProfileViewerId, settleProfilePreference } from './profilePreferenceCache'

interface FavoriteCity {
  city: string
  state: string
}

interface SetFavoriteCitiesResponse {
  success: boolean
  message: string
  cities: FavoriteCity[]
}

/**
 * Mutation hook to save favorite cities.
 * On success the stored list goes into the cached profile at once, so a reader
 * never sees the old list between the save and the profile refetch it starts.
 */
export const useSetFavoriteCities = () => {
  const queryClient = useQueryClient()

  return useMutation({
    // Each save carries the whole list, so saves from two controls go out in
    // order and the server ends on the last one.
    scope: { id: 'favorite_cities' },
    mutationFn: async (cities: FavoriteCity[]): Promise<SetFavoriteCitiesResponse> => {
      return apiRequest<SetFavoriteCitiesResponse>(
        API_ENDPOINTS.AUTH.FAVORITE_CITIES,
        {
          method: 'PUT',
          body: JSON.stringify({ cities }),
        }
      )
    },
    onMutate: () => ({
      viewerId: readProfileViewerId(
        queryClient.getQueryData(queryKeys.auth.profile)
      ),
    }),
    onSuccess: (response, _cities, context) => {
      queryClient.setQueryData(queryKeys.auth.profile, (cached: unknown) =>
        settleProfilePreference(
          cached,
          context.viewerId,
          'favorite_cities',
          response.cities
        )
      )
      void refetchSignedInProfile(queryClient)
    },
  })
}
