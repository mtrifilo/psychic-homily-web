import { describe, it, expect, vi, beforeEach } from 'vitest'
import { act, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import {
  createTestQueryClient,
  createWrapperWithClient,
  renderWithProviders,
} from '@/test/utils'
import { queryKeys } from '@/lib/queryClient'
import { FavoriteCitiesSettings } from './favorite-cities'

type City = { city: string; state: string }

const mockSave = vi.fn<(cities: City[]) => Promise<unknown>>()
let mockProfileData:
  | { user?: { id?: number; preferences?: { favorite_cities?: City[] } } }
  | undefined
let mockCitiesData:
  | { cities?: (City & { show_count: number })[] }
  | undefined
let mockCitiesLoading = false

vi.mock('@/features/auth', () => ({
  useProfile: () => ({ data: mockProfileData }),
  useSetFavoriteCities: () => ({ mutateAsync: mockSave }),
}))

const mockUseShowCities = vi.fn()
vi.mock('@/features/shows', () => ({
  useShowCities: (options?: unknown) => {
    mockUseShowCities(options)
    return { data: mockCitiesData, isLoading: mockCitiesLoading }
  },
}))

const PHOENIX = { city: 'Phoenix', state: 'AZ' }
const TEMPE = { city: 'Tempe', state: 'AZ' }
const TUCSON = { city: 'Tucson', state: 'AZ' }
const BISBEE = { city: 'Bisbee', state: 'AZ' }

const favorites = (...cities: City[]) => {
  mockProfileData = { user: { preferences: { favorite_cities: cities } } }
}
const numbered = (count: number, prefix = 'Sampleton') =>
  Array.from({ length: count }, (_, i) => ({
    city: `${prefix} ${String(i).padStart(3, '0')}`,
    state: 'AZ',
  }))

const pickedArea = () =>
  within(screen.getByRole('group', { name: 'Your favorite cities' }))
const pickedNames = () =>
  pickedArea()
    .queryAllByRole('button', { name: /^Remove / })
    .map(b => b.getAttribute('aria-label')!.replace('Remove ', ''))
const letter = (name: string) => screen.getByRole('button', { name })
const search = () => screen.getByRole('searchbox', { name: 'Search cities' })
const cityChip = (name: RegExp) => screen.getByRole('button', { name })

/** A save the test settles by hand. */
function heldSave() {
  let resolve!: () => void
  let reject!: () => void
  mockSave.mockImplementationOnce(
    () =>
      new Promise((res, rej) => {
        resolve = () => res({})
        reject = () => rej(new Error('save failed'))
      })
  )
  return {
    resolve: () => act(async () => resolve()),
    reject: () => act(async () => reject()),
  }
}

describe('FavoriteCitiesSettings', () => {
  beforeEach(() => {
    mockSave.mockReset()
    mockSave.mockResolvedValue({})
    favorites()
    mockCitiesLoading = false
    mockCitiesData = {
      cities: [
        { ...PHOENIX, show_count: 8 },
        { ...TEMPE, show_count: 3 },
        { ...TUCSON, show_count: 5 },
        { city: 'Taos', state: 'NM', show_count: 1 },
      ],
    }
  })

  describe('before a letter or a search', () => {
    it('lists no cities beyond the Popular row', () => {
      renderWithProviders(<FavoriteCitiesSettings />)

      const popular = within(screen.getByRole('group', { name: 'Popular cities' }))
      expect(popular.getAllByRole('button').map(b => b.textContent)).toEqual([
        'Phoenix, AZ(8)',
        'Tucson, AZ(5)',
        'Tempe, AZ(3)',
      ])
      expect(screen.queryByText(/Taos/)).not.toBeInTheDocument()
      expect(
        screen.getByText(
          'No favorite cities yet. Search or pick a letter to add one.'
        )
      ).toBeInTheDocument()
    })

    it('drops the Popular row once a city is picked', async () => {
      renderWithProviders(<FavoriteCitiesSettings />)
      await userEvent.click(cityChip(/^Phoenix, AZ/))

      expect(mockSave).toHaveBeenCalledWith([PHOENIX])
      expect(pickedNames()).toEqual(['Phoenix, AZ'])
      expect(screen.queryByText('Popular')).not.toBeInTheDocument()
      // The tapped chip is gone, so the focus moved off it and not to the page.
      expect(
        screen.getByRole('group', { name: 'Your favorite cities' })
      ).toHaveFocus()
    })

    it('shows picked cities while the city list loads, none of them outlined', () => {
      favorites(PHOENIX, BISBEE)
      mockCitiesData = undefined
      mockCitiesLoading = true
      renderWithProviders(<FavoriteCitiesSettings />)

      expect(pickedNames()).toEqual(['Phoenix, AZ', 'Bisbee, AZ'])
      expect(screen.getByText('Loading cities...')).toBeInTheDocument()
      expect(screen.queryByText(/^Outlined cities/)).not.toBeInTheDocument()
      expect(screen.queryByRole('searchbox')).not.toBeInTheDocument()
    })

    it('offers nothing to tap until the stored list is known', () => {
      mockProfileData = undefined
      renderWithProviders(<FavoriteCitiesSettings />)

      expect(screen.queryByRole('button')).not.toBeInTheDocument()
    })

    it('says so when no city has upcoming shows', () => {
      mockCitiesData = { cities: [] }
      renderWithProviders(<FavoriteCitiesSettings />)

      expect(
        screen.getByText('No cities with upcoming shows found.')
      ).toBeInTheDocument()
    })
  })

  describe('letters', () => {
    it('opens a letter A to Z and folds it away on a second tap', async () => {
      renderWithProviders(<FavoriteCitiesSettings />)
      await userEvent.click(letter('T'))

      expect(letter('T')).toHaveAttribute('aria-pressed', 'true')
      const results = within(
        screen.getByRole('region', { name: 'Cities starting with T' })
      )
      expect(
        results.getAllByRole('button', { name: /, / }).map(b => b.textContent)
      ).toEqual(['Taos, NM(1)', 'Tempe, AZ(3)', 'Tucson, AZ(5)'])

      await userEvent.click(letter('T'))
      expect(screen.queryByRole('region')).not.toBeInTheDocument()
    })

    it('returns the focus to the letter on Close', async () => {
      renderWithProviders(<FavoriteCitiesSettings />)
      await userEvent.click(letter('T'))
      await userEvent.click(screen.getByRole('button', { name: 'Close' }))

      expect(screen.queryByRole('region')).not.toBeInTheDocument()
      expect(letter('T')).toHaveFocus()
    })

    it('disables a letter with no cities', () => {
      renderWithProviders(<FavoriteCitiesSettings />)

      expect(letter('X')).toBeDisabled()
      expect(letter('P')).toBeEnabled()
    })

    it('has a # cell only when a city needs one', async () => {
      const { unmount } = renderWithProviders(<FavoriteCitiesSettings />)
      const name = 'Cities starting with a number or symbol'
      expect(screen.queryByRole('button', { name })).not.toBeInTheDocument()
      unmount()

      mockCitiesData!.cities!.push({
        city: '29 Palms',
        state: 'CA',
        show_count: 1,
      })
      renderWithProviders(<FavoriteCitiesSettings />)
      await userEvent.click(screen.getByRole('button', { name }))
      expect(cityChip(/^29 Palms, CA/)).toBeInTheDocument()
    })

    it('shows a long letter 100 at a time', async () => {
      mockCitiesData = {
        cities: numbered(150).map(c => ({ ...c, show_count: 1 })),
      }
      renderWithProviders(<FavoriteCitiesSettings />)
      await userEvent.click(letter('S'))

      expect(screen.getAllByRole('button', { name: /^Sampleton/ })).toHaveLength(100)
      expect(screen.getByText('Showing 100 of 150')).toBeInTheDocument()

      await userEvent.click(screen.getByRole('button', { name: /^Show next 50/ }))
      expect(screen.getAllByRole('button', { name: /^Sampleton/ })).toHaveLength(150)
      expect(screen.queryByText(/^Showing/)).not.toBeInTheDocument()
      expect(cityChip(/^Sampleton 100/)).toHaveFocus()
    })
  })

  describe('search', () => {
    it('replaces an open letter, and a letter replaces the text', async () => {
      renderWithProviders(<FavoriteCitiesSettings />)
      await userEvent.click(letter('P'))
      await userEvent.type(search(), 'tem')

      expect(letter('P')).toHaveAttribute('aria-pressed', 'false')
      expect(
        screen.getByRole('region', { name: 'Cities matching "tem"' })
      ).toBeInTheDocument()
      expect(cityChip(/^Tempe, AZ/)).toBeInTheDocument()

      await userEvent.click(letter('P'))
      expect(search()).toHaveValue('')
      expect(
        screen.getByRole('region', { name: 'Cities starting with P' })
      ).toBeInTheDocument()
    })

    it('says when nothing matches, and Clear search returns to the box', async () => {
      renderWithProviders(<FavoriteCitiesSettings />)
      await userEvent.type(search(), 'xq')

      expect(
        screen.getByText('Only cities with upcoming shows can be added.')
      ).toBeInTheDocument()
      await userEvent.click(screen.getByRole('button', { name: 'Clear search' }))
      expect(search()).toHaveValue('')
      expect(search()).toHaveFocus()
      expect(screen.queryByRole('region')).not.toBeInTheDocument()
    })
  })

  describe('picked cities', () => {
    it('keeps a picked city with no upcoming shows, outlined and removable', async () => {
      favorites(PHOENIX, BISBEE)
      renderWithProviders(<FavoriteCitiesSettings />)

      expect(screen.getByText(/^Outlined cities have no upcoming shows/)).toBeInTheDocument()
      expect(pickedArea().getByText('Bisbee, AZ')).toHaveClass('border-separator')
      expect(pickedArea().getByText('Phoenix, AZ')).not.toHaveClass('border-separator')

      await userEvent.click(screen.getByRole('button', { name: 'Remove Bisbee, AZ' }))
      expect(mockSave).toHaveBeenCalledWith([PHOENIX])
      expect(screen.queryByText(/^Outlined cities/)).not.toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'Remove Phoenix, AZ' })).toHaveFocus()
    })

    it('removes a picked city from its lit chip in a letter', async () => {
      favorites(PHOENIX, TEMPE)
      renderWithProviders(<FavoriteCitiesSettings />)
      await userEvent.click(letter('P'))
      const chip = cityChip(/^Phoenix, AZ/)
      expect(chip).toHaveAttribute('aria-pressed', 'true')

      await userEvent.click(chip)
      expect(mockSave).toHaveBeenCalledWith([TEMPE])
      expect(chip).toHaveAttribute('aria-pressed', 'false')
    })

    it('folds past ten and opens in place', async () => {
      favorites(...numbered(14))
      renderWithProviders(<FavoriteCitiesSettings />)

      expect(pickedNames()).toHaveLength(10)
      expect(screen.getByText('14 cities selected')).toBeInTheDocument()
      await userEvent.click(screen.getByRole('button', { name: 'Show all 14' }))
      expect(pickedNames()).toHaveLength(14)
      await userEvent.click(screen.getByRole('button', { name: 'Show fewer' }))
      expect(pickedNames()).toHaveLength(10)
    })

    it('counts one city in the singular and clears it', async () => {
      favorites(PHOENIX)
      renderWithProviders(<FavoriteCitiesSettings />)

      expect(screen.getByText('1 city selected')).toBeInTheDocument()
      await userEvent.click(screen.getByRole('button', { name: 'Clear all' }))
      expect(mockSave).toHaveBeenCalledWith([])
      expect(screen.queryByText(/selected/)).not.toBeInTheDocument()
    })
  })

  describe('saving', () => {
    it('says Saving, then Saved', async () => {
      const save = heldSave()
      renderWithProviders(<FavoriteCitiesSettings />)
      await userEvent.click(cityChip(/^Phoenix, AZ/))
      expect(screen.getByText('Saving...')).toBeInTheDocument()

      await save.resolve()
      expect(screen.getByText('Saved')).toBeInTheDocument()
      expect(screen.queryByText('Saving...')).not.toBeInTheDocument()
    })

    it('keeps both of two quick taps, one request at a time', async () => {
      const first = heldSave()
      const second = heldSave()
      renderWithProviders(<FavoriteCitiesSettings />)
      await userEvent.click(letter('T'))
      await userEvent.click(cityChip(/^Tempe, AZ/))
      await userEvent.click(cityChip(/^Tucson, AZ/))
      await userEvent.click(cityChip(/^Taos, NM/))

      expect(pickedNames()).toEqual(['Tempe, AZ', 'Tucson, AZ', 'Taos, NM'])
      expect(mockSave.mock.calls).toEqual([[[TEMPE]]])

      await first.resolve()
      expect(mockSave).toHaveBeenCalledTimes(2)
      expect(mockSave).toHaveBeenLastCalledWith([
        TEMPE,
        TUCSON,
        { city: 'Taos', state: 'NM' },
      ])
      expect(screen.queryByText('Saved')).not.toBeInTheDocument()
      await second.resolve()
      expect(screen.getByText('Saved')).toBeInTheDocument()
    })

    it('goes back to the stored list when a save fails', async () => {
      favorites(PHOENIX)
      const save = heldSave()
      renderWithProviders(<FavoriteCitiesSettings />)
      await userEvent.click(letter('T'))
      await userEvent.click(cityChip(/^Tempe, AZ/))
      await userEvent.click(cityChip(/^Tucson, AZ/))
      await save.reject()

      expect(screen.getByText('Failed to save. Please try again.')).toBeInTheDocument()
      expect(pickedNames()).toEqual(['Phoenix, AZ'])
      expect(cityChip(/^Tempe, AZ/)).toHaveAttribute('aria-pressed', 'false')
      expect(mockSave).toHaveBeenCalledTimes(1)

      await userEvent.click(cityChip(/^Tempe, AZ/))
      expect(mockSave).toHaveBeenLastCalledWith([PHOENIX, TEMPE])
    })

    it("neither shows nor sends one account's unsaved list to the next", async () => {
      const save = heldSave()
      const account = (id: number, ...cities: City[]) => {
        mockProfileData = { user: { id, preferences: { favorite_cities: cities } } }
        queryClient.setQueryData(queryKeys.auth.profile, mockProfileData)
      }
      const queryClient = createTestQueryClient()
      // The test client drops an entry nothing observes.
      queryClient.setQueryDefaults(queryKeys.auth.profile, { gcTime: Infinity })
      account(1)
      const { rerender } = render(<FavoriteCitiesSettings />, {
        wrapper: createWrapperWithClient(queryClient),
      })
      await userEvent.click(letter('T'))
      await userEvent.click(cityChip(/^Tempe, AZ/))
      await userEvent.click(cityChip(/^Taos, NM/))

      account(2, TUCSON)
      rerender(<FavoriteCitiesSettings />)
      await save.resolve()

      expect(pickedNames()).toEqual(['Tucson, AZ'])
      expect(screen.queryByText('Saved')).not.toBeInTheDocument()
      expect(mockSave).toHaveBeenCalledTimes(1)
    })

    describe('at 20 cities', () => {
      const LIMIT = 'You can pick up to 20 cities. Remove one to add another.'
      const FAILED = 'Failed to save. Please try again.'

      it('refuses another pick, says why and saves nothing', async () => {
        favorites(...numbered(20))
        renderWithProviders(<FavoriteCitiesSettings />)
        await userEvent.click(letter('T'))
        await userEvent.click(cityChip(/^Tempe, AZ/))

        expect(screen.getByText(LIMIT)).toBeInTheDocument()
        expect(screen.queryByText(FAILED)).not.toBeInTheDocument()
        expect(mockSave).not.toHaveBeenCalled()
        expect(screen.getByText('20 cities selected')).toBeInTheDocument()
        expect(cityChip(/^Tempe, AZ/)).toHaveAttribute('aria-pressed', 'false')
      })

      it('drops the message once a city is removed, and then takes a pick', async () => {
        favorites(...numbered(20))
        renderWithProviders(<FavoriteCitiesSettings />)
        await userEvent.click(letter('T'))
        await userEvent.click(cityChip(/^Tempe, AZ/))
        await userEvent.click(
          screen.getByRole('button', { name: 'Remove Sampleton 000, AZ' })
        )

        expect(screen.queryByText(LIMIT)).not.toBeInTheDocument()
        expect(mockSave).toHaveBeenLastCalledWith(numbered(20).slice(1))

        await userEvent.click(cityChip(/^Tempe, AZ/))
        expect(screen.queryByText(LIMIT)).not.toBeInTheDocument()
        expect(mockSave).toHaveBeenLastCalledWith([
          ...numbered(20).slice(1),
          TEMPE,
        ])
      })

      it('still says a save failed when one does', async () => {
        favorites(...numbered(20))
        mockSave.mockRejectedValueOnce(new Error('save failed'))
        renderWithProviders(<FavoriteCitiesSettings />)
        await userEvent.click(
          screen.getByRole('button', { name: 'Remove Sampleton 000, AZ' })
        )

        expect(screen.getByText(FAILED)).toBeInTheDocument()
        expect(screen.queryByText(LIMIT)).not.toBeInTheDocument()
        expect(screen.getByText('20 cities selected')).toBeInTheDocument()
      })

      it('keeps the picks still being saved when one more is refused', async () => {
        favorites(...numbered(18))
        const first = heldSave()
        renderWithProviders(<FavoriteCitiesSettings />)
        await userEvent.click(letter('T'))
        await userEvent.click(cityChip(/^Tempe, AZ/))
        await userEvent.click(cityChip(/^Tucson, AZ/))
        await userEvent.click(cityChip(/^Taos, NM/))
        expect(screen.getByText(LIMIT)).toBeInTheDocument()
        await first.resolve()

        expect(mockSave).toHaveBeenLastCalledWith([...numbered(18), TEMPE, TUCSON])
        expect(screen.getByText('20 cities selected')).toBeInTheDocument()
        expect(screen.getByText(LIMIT)).toBeInTheDocument()
      })

      it('reports the failure when the running save fails after a refusal', async () => {
        favorites(...numbered(19))
        const save = heldSave()
        renderWithProviders(<FavoriteCitiesSettings />)
        await userEvent.click(letter('T'))
        await userEvent.click(cityChip(/^Tempe, AZ/))
        await userEvent.click(cityChip(/^Taos, NM/))
        await save.reject()

        expect(screen.getByText(FAILED)).toBeInTheDocument()
        expect(screen.getByText('19 cities selected')).toBeInTheDocument()
      })
    })

    it('reads the profile again after a failed save', async () => {
      const queryClient = createTestQueryClient()
      const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
      mockSave.mockRejectedValueOnce(new Error('answer lost'))
      render(<FavoriteCitiesSettings />, {
        wrapper: createWrapperWithClient(queryClient),
      })
      await userEvent.click(cityChip(/^Phoenix, AZ/))

      expect(invalidate).toHaveBeenCalledWith({
        queryKey: queryKeys.auth.profile,
      })
    })

    it('follows the profile when the stored list changes elsewhere', async () => {
      const { rerender } = renderWithProviders(<FavoriteCitiesSettings />)
      await userEvent.click(cityChip(/^Phoenix, AZ/))
      favorites(TUCSON)
      rerender(<FavoriteCitiesSettings />)

      expect(pickedNames()).toEqual(['Tucson, AZ'])
    })
  })
})

describe('the city counts', () => {
  it('leave party nights out', () => {
    favorites(PHOENIX)
    renderWithProviders(<FavoriteCitiesSettings />)
    expect(mockUseShowCities).toHaveBeenCalledWith({ excludePartyNights: true })
  })
})
