import { useState } from 'react'
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { screen, fireEvent, act } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderWithProviders } from '@/test/utils'
import { useForm } from '@tanstack/react-form'
import { VenueInput } from './VenueInput'

// Mock search results
let mockSearchData: { venues: Array<{ id: number; name: string; slug: string; city?: string; state?: string }> } | undefined

vi.mock('../hooks/useVenueSearch', () => ({
  useVenueSearch: () => ({
    data: mockSearchData,
    isLoading: false,
  }),
}))

// getVenueLocation stubbed (simplified join, not the real formatting rule) —
// these tests assert dropdown mechanics, not location formatting.
vi.mock('../types', async importOriginal => ({
  ...(await importOriginal<typeof import('../types')>()),
  getVenueLocation: (venue: { city?: string; state?: string }) =>
    [venue.city, venue.state].filter(Boolean).join(', '),
}))

function TestVenueInput() {
  const form = useForm({
    defaultValues: { venue: '' },
  })

  return (
    <form.Field name="venue">
      {field => (
        <VenueInput field={field} />
      )}
    </form.Field>
  )
}

describe('VenueInput ARIA combobox attributes', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockSearchData = undefined
  })

  it('has role="combobox" on the input', () => {
    renderWithProviders(<TestVenueInput />)
    const input = screen.getByPlaceholderText('Enter venue name')
    expect(input).toHaveAttribute('role', 'combobox')
  })

  it('has aria-autocomplete="list" on the input', () => {
    renderWithProviders(<TestVenueInput />)
    const input = screen.getByPlaceholderText('Enter venue name')
    expect(input).toHaveAttribute('aria-autocomplete', 'list')
  })

  it('has aria-expanded="false" when dropdown is closed', () => {
    renderWithProviders(<TestVenueInput />)
    const input = screen.getByPlaceholderText('Enter venue name')
    expect(input).toHaveAttribute('aria-expanded', 'false')
  })

  it('has aria-controls pointing to the listbox id', () => {
    renderWithProviders(<TestVenueInput />)
    const input = screen.getByPlaceholderText('Enter venue name')
    expect(input).toHaveAttribute('aria-controls')
    const controlsId = input.getAttribute('aria-controls')
    expect(controlsId).toContain('venue-listbox')
  })

  it('shows listbox with role="listbox" when dropdown is open with results', async () => {
    mockSearchData = {
      venues: [
        { id: 1, name: 'The Rebel Lounge', slug: 'the-rebel-lounge', city: 'Phoenix', state: 'AZ' },
        { id: 2, name: 'Rebel Room', slug: 'rebel-room', city: 'Tempe', state: 'AZ' },
      ],
    }

    const user = userEvent.setup()
    renderWithProviders(<TestVenueInput />)

    const input = screen.getByPlaceholderText('Enter venue name')
    await user.type(input, 'Rebel')

    const listbox = screen.getByRole('listbox')
    expect(listbox).toBeInTheDocument()

    // The listbox id should match aria-controls
    const controlsId = input.getAttribute('aria-controls')
    expect(listbox).toHaveAttribute('id', controlsId)
  })

  it('has role="option" on each dropdown item', async () => {
    mockSearchData = {
      venues: [
        { id: 1, name: 'The Rebel Lounge', slug: 'the-rebel-lounge', city: 'Phoenix', state: 'AZ' },
        { id: 2, name: 'Rebel Room', slug: 'rebel-room', city: 'Tempe', state: 'AZ' },
      ],
    }

    const user = userEvent.setup()
    renderWithProviders(<TestVenueInput />)

    const input = screen.getByPlaceholderText('Enter venue name')
    await user.type(input, 'Rebel')

    const options = screen.getAllByRole('option')
    expect(options).toHaveLength(2)
  })

  it('sets aria-expanded="true" when dropdown is open with results', async () => {
    mockSearchData = {
      venues: [
        { id: 1, name: 'The Rebel Lounge', slug: 'the-rebel-lounge', city: 'Phoenix', state: 'AZ' },
      ],
    }

    const user = userEvent.setup()
    renderWithProviders(<TestVenueInput />)

    const input = screen.getByPlaceholderText('Enter venue name')
    await user.type(input, 'Rebel')

    expect(input).toHaveAttribute('aria-expanded', 'true')
  })

  it('keeps its suggestions open when the box is left and entered again', () => {
    mockSearchData = { venues: [{ id: 1, name: 'The Rebel Lounge', slug: 'the-rebel-lounge' }] }
    vi.useFakeTimers()
    try {
      renderWithProviders(<TestVenueInput />)
      const input = screen.getByPlaceholderText('Enter venue name')
      fireEvent.change(input, { target: { value: 'The' } })
      fireEvent.blur(input)
      fireEvent.focus(input)
      fireEvent.change(input, { target: { value: 'The R' } })
      act(() => {
        vi.advanceTimersByTime(1000)
      })
      expect(screen.getByRole('option', { name: /The Rebel/ })).toBeInTheDocument()

      fireEvent.blur(input)
      act(() => {
        vi.advanceTimersByTime(1000)
      })
      expect(screen.queryByRole('option')).not.toBeInTheDocument()
    } finally {
      vi.useRealTimers()
    }
  })

  // The blur confirm delay used to be an untracked `setTimeout`, so it still
  // fired ~150ms after unmount and called `setState` into a torn-down React
  // DOM. Under vitest that lands after jsdom teardown and throws
  // `ReferenceError: window is not defined`, failing the whole run.
  it('leaves no pending blur timer behind on unmount', () => {
    vi.useFakeTimers()
    try {
      const { unmount } = renderWithProviders(<TestVenueInput />)
      fireEvent.blur(screen.getByPlaceholderText('Enter venue name'))
      expect(vi.getTimerCount()).toBeGreaterThan(0)

      unmount()
      expect(vi.getTimerCount()).toBe(0)
    } finally {
      vi.useRealTimers()
    }
  })
})

// The venue selection the form is holding is the id and the IANA zone the show
// edit payload is built from. A blur that re-resolves the name is only correct
// when the user actually changed it.
describe('VenueInput blur confirm', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockSearchData = undefined
  })

  function SeededVenueInput({
    onVenueSelect,
  }: {
    onVenueSelect: (venue: unknown) => void
  }) {
    const form = useForm({ defaultValues: { venue: 'Hall Ohne Zone' } })
    return (
      <form.Field name="venue">
        {field => <VenueInput field={field} onVenueSelect={onVenueSelect} />}
      </form.Field>
    )
  }

  // `useVenueSearch` is disabled for an empty query, so there are no results to
  // match a name the user never typed into. Re-resolving it can therefore only
  // ever clear the selection.
  it('leaves the selection alone when the field is blurred without being typed into', async () => {
    const onVenueSelect = vi.fn()
    const user = userEvent.setup()
    renderWithProviders(<SeededVenueInput onVenueSelect={onVenueSelect} />)

    await user.click(screen.getByPlaceholderText('Enter venue name'))
    await user.tab()
    // Past the 150ms confirm delay the blur schedules.
    await act(async () => {
      await new Promise(resolve => setTimeout(resolve, 300))
    })

    expect(onVenueSelect).not.toHaveBeenCalled()
  })

  it('still reports a typed name that matches no venue as a new one', async () => {
    const onVenueSelect = vi.fn()
    const user = userEvent.setup()
    renderWithProviders(<SeededVenueInput onVenueSelect={onVenueSelect} />)

    const input = screen.getByPlaceholderText('Enter venue name')
    await user.clear(input)
    await user.type(input, 'Somewhere Else')
    await user.tab()
    await act(async () => {
      await new Promise(resolve => setTimeout(resolve, 300))
    })

    expect(onVenueSelect).toHaveBeenCalledWith(null)
  })

  it('settles a name typed over a picked venue', async () => {
    mockSearchData = {
      venues: [
        { id: 42, name: 'Hall Ohne Zone', slug: 'hall-ohne-zone' },
        { id: 43, name: 'Hall Two', slug: 'hall-two' },
      ],
    }
    const onVenueSelect = vi.fn()
    const user = userEvent.setup()
    renderWithProviders(<SeededVenueInput onVenueSelect={onVenueSelect} />)

    const input = screen.getByPlaceholderText('Enter venue name')
    await user.type(input, ' ')
    fireEvent.mouseDown(screen.getByRole('option', { name: /Hall Ohne Zone/ }))
    await user.clear(input)
    await user.type(input, 'hall two')
    await user.tab()
    await act(async () => {
      await new Promise(resolve => setTimeout(resolve, 300))
    })

    expect(onVenueSelect).toHaveBeenLastCalledWith(expect.objectContaining({ id: 43 }))
  })

  describe('two venues that share a name', () => {
    const berlin = { id: 42, name: 'The Crescent', slug: 'the-crescent-berlin', city: 'Berlin' }
    const york = { id: 43, name: 'The Crescent', slug: 'the-crescent-york', city: 'York' }

    // Holds the selection as the show form does: dropped as soon as it types.
    function VenueForm({ opened }: { opened?: number }) {
      const [id, setId] = useState(opened)
      const form = useForm({ defaultValues: { venue: 'The Crescent' } })
      return (
        <>
          <form.Field name="venue">
            {field => (
              <VenueInput field={field} selectedVenueId={id} onVenueSelect={venue => setId(venue?.id)} />
            )}
          </form.Field>
          <output>{id ?? 'none'}</output>
        </>
      )
    }

    const editRestoreAndLeave = async () => {
      const user = userEvent.setup()
      await user.type(screen.getByPlaceholderText('Enter venue name'), 's{Backspace}')
      expect(screen.getByRole('status')).toHaveTextContent('none')
      await user.tab()
      await act(async () => {
        await new Promise(resolve => setTimeout(resolve, 300))
      })
    }

    beforeEach(() => {
      mockSearchData = { venues: [berlin, york] }
    })

    it('keeps the picked one when its name is edited and restored', async () => {
      renderWithProviders(<VenueForm />)
      fireEvent.change(screen.getByPlaceholderText('Enter venue name'), { target: { value: 'The' } })
      fireEvent.mouseDown(screen.getByRole('option', { name: /York/ }))
      await editRestoreAndLeave()
      expect(screen.getByRole('status')).toHaveTextContent('43')
    })

    it('keeps the one the form opened with', async () => {
      renderWithProviders(<VenueForm opened={43} />)
      await editRestoreAndLeave()
      expect(screen.getByRole('status')).toHaveTextContent('43')
    })
  })

  // The branch the early return sits directly on top of, and the only way a
  // cleared selection is ever restored: a typed name that matches a venue
  // exactly re-selects it rather than reporting a new one.
  it('re-selects a venue whose name the user typed exactly', async () => {
    mockSearchData = {
      venues: [
        { id: 42, name: 'Hall Ohne Zone', slug: 'hall-ohne-zone', city: 'Berlin', state: '' },
      ],
    }
    const onVenueSelect = vi.fn()
    const user = userEvent.setup()
    renderWithProviders(<SeededVenueInput onVenueSelect={onVenueSelect} />)

    const input = screen.getByPlaceholderText('Enter venue name')
    await user.clear(input)
    await user.type(input, 'hall ohne zone')
    await user.tab()
    await act(async () => {
      await new Promise(resolve => setTimeout(resolve, 300))
    })

    // Not `null`: the match is what carries the venue's id and IANA zone back
    // to the form.
    expect(onVenueSelect).toHaveBeenLastCalledWith(
      expect.objectContaining({ id: 42, name: 'Hall Ohne Zone' })
    )
    // And the field takes the venue's own casing.
    expect(input).toHaveValue('Hall Ohne Zone')
  })
})
