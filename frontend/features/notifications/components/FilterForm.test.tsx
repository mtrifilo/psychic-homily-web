import React, { useState } from 'react'
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, waitFor, fireEvent } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { NotificationFilter } from '../types'

// ── Mocks ──────────────────────────────────────────

const mockCreateMutate = vi.fn()
const mockUpdateMutate = vi.fn()

vi.mock('../hooks', () => ({
  useCreateFilter: () => ({
    mutate: mockCreateMutate,
    isPending: false,
  }),
  useUpdateFilter: () => ({
    mutate: mockUpdateMutate,
    isPending: false,
  }),
}))

// Mock search hooks used by MultiSelectSearch
vi.mock('@/features/artists/hooks/useArtistSearch', () => ({
  useArtistSearch: () => ({
    data: { artists: [] as unknown[] },
    isLoading: false,
  }),
}))

vi.mock('@/features/venues/hooks/useVenueSearch', () => ({
  useVenueSearch: () => ({
    data: { venues: [] as unknown[] },
    isLoading: false,
  }),
}))

const mockUseLabelSearch = vi.fn((_options: { query: string }) => ({
  data: { labels: [{ id: 7, name: 'Sub Pop' }] },
  isLoading: false,
}))
vi.mock('@/features/labels/hooks/useLabelSearch', () => ({
  useLabelSearch: (options: { query: string }) => mockUseLabelSearch(options),
}))

vi.mock('@/features/tags/hooks', () => ({
  useSearchTags: () => ({
    data: { tags: [] as unknown[] },
    isLoading: false,
  }),
}))

const mockApiRequest = vi.fn()
vi.mock('@/lib/api', () => ({
  apiRequest: (...args: unknown[]) => mockApiRequest(...args),
  API_ENDPOINTS: {
    LABELS: { GET: (id: number) => `/labels/${id}` },
    ARTISTS: { GET: (id: number) => `/artists/${id}` },
    VENUES: { GET: (id: number) => `/venues/${id}` },
    TAGS: { GET: (id: number) => `/tags/${id}` },
  },
  API_BASE_URL: '',
}))

import { FilterForm } from './FilterForm'

function createQueryClient() {
  return new QueryClient({
    defaultOptions: {
      queries: { retry: false, gcTime: 0 },
      mutations: { retry: false },
    },
  })
}

function renderWithProviders(ui: React.ReactElement) {
  const queryClient = createQueryClient()
  return render(
    <QueryClientProvider client={queryClient}>{ui}</QueryClientProvider>
  )
}

function makeFilter(overrides: Partial<NotificationFilter> = {}): NotificationFilter {
  return {
    id: 1,
    name: 'PHX punk shows',
    source: 'user',
    is_active: true,
    artist_ids: [1, 2],
    venue_ids: null,
    label_ids: null,
    tag_ids: null,
    exclude_tag_ids: null,
    cities: null,
    price_max_cents: null,
    notify_email: true,
    notify_in_app: true,
    notify_push: false,
    match_count: 5,
    last_matched_at: null,
    created_at: '2025-01-01T00:00:00Z',
    updated_at: '2025-01-01T00:00:00Z',
    ...overrides,
  }
}

// Email is the form's only switch: a match always reaches the inbox, so there
// is no in-app one.
function getEmailSwitch(): HTMLElement {
  return screen.getByRole('switch')
}

describe('FilterForm', () => {
  const mockOnOpenChange = vi.fn()

  beforeEach(() => {
    vi.clearAllMocks()
  })

  // ── Create mode ──

  it('renders "New custom alert" title in create mode', () => {
    renderWithProviders(
      <FilterForm open={true} onOpenChange={mockOnOpenChange} />
    )

    expect(screen.getByText('New custom alert')).toBeInTheDocument()
  })

  it('renders description text in create mode', () => {
    renderWithProviders(
      <FilterForm open={true} onOpenChange={mockOnOpenChange} />
    )

    expect(
      screen.getByText(/Build an alert to be told when matching shows are added/)
    ).toBeInTheDocument()
  })

  it('renders "Create Filter" submit button in create mode', () => {
    renderWithProviders(
      <FilterForm open={true} onOpenChange={mockOnOpenChange} />
    )

    expect(
      screen.getByRole('button', { name: 'Create alert' })
    ).toBeInTheDocument()
  })

  it('renders Cancel button', () => {
    renderWithProviders(
      <FilterForm open={true} onOpenChange={mockOnOpenChange} />
    )

    expect(screen.getByRole('button', { name: 'Cancel' })).toBeInTheDocument()
  })

  it('calls onOpenChange(false) when Cancel is clicked', async () => {
    const user = userEvent.setup()
    renderWithProviders(
      <FilterForm open={true} onOpenChange={mockOnOpenChange} />
    )

    await user.click(screen.getByRole('button', { name: 'Cancel' }))

    expect(mockOnOpenChange).toHaveBeenCalledWith(false)
  })

  it('searches labels by what was typed', async () => {
    const user = userEvent.setup()
    renderWithProviders(
      <FilterForm open={true} onOpenChange={mockOnOpenChange} />
    )

    await user.type(screen.getByPlaceholderText('Search labels...'), 'sub')

    expect(mockUseLabelSearch).toHaveBeenLastCalledWith({ query: 'sub' })
    expect(screen.getByRole('button', { name: 'Sub Pop' })).toBeInTheDocument()
  })

  // ── Edit mode ──

  it('renders "Edit custom alert" title in edit mode', () => {
    renderWithProviders(
      <FilterForm
        open={true}
        onOpenChange={mockOnOpenChange}
        filter={makeFilter()}
      />
    )

    expect(
      screen.getByText('Edit custom alert')
    ).toBeInTheDocument()
  })

  it('renders "Save Changes" submit button in edit mode', () => {
    renderWithProviders(
      <FilterForm
        open={true}
        onOpenChange={mockOnOpenChange}
        filter={makeFilter()}
      />
    )

    expect(
      screen.getByRole('button', { name: 'Save Changes' })
    ).toBeInTheDocument()
  })

  it('pre-populates name field when editing', () => {
    renderWithProviders(
      <FilterForm
        open={true}
        onOpenChange={mockOnOpenChange}
        filter={makeFilter({ name: 'My Filter' })}
      />
    )

    const nameInput = screen.getByLabelText('Alert name') as HTMLInputElement
    expect(nameInput.value).toBe('My Filter')
  })

  it('re-populates when a different filter is passed while open', () => {
    const queryClient = createQueryClient()
    const ui = (filter: NotificationFilter) => (
      <QueryClientProvider client={queryClient}>
        <FilterForm open={true} onOpenChange={mockOnOpenChange} filter={filter} />
      </QueryClientProvider>
    )
    const { rerender } = render(ui(makeFilter({ id: 1, name: 'First' })))
    const nameInput = screen.getByLabelText('Alert name') as HTMLInputElement
    expect(nameInput.value).toBe('First')

    rerender(ui(makeFilter({ id: 2, name: 'Second' })))
    expect(
      (screen.getByLabelText('Alert name') as HTMLInputElement).value
    ).toBe('Second')
  })

  it('keeps edits across re-renders with the same filter, and discards them on reopen', () => {
    const queryClient = createQueryClient()
    const filter = makeFilter({ name: 'Saved Name' })
    const ui = (open: boolean) => (
      <QueryClientProvider client={queryClient}>
        <FilterForm open={open} onOpenChange={mockOnOpenChange} filter={filter} />
      </QueryClientProvider>
    )
    const { rerender } = render(ui(true))
    fireEvent.change(screen.getByLabelText('Alert name'), {
      target: { value: 'Unsaved edit' },
    })
    rerender(ui(true))
    expect(
      (screen.getByLabelText('Alert name') as HTMLInputElement).value
    ).toBe('Unsaved edit')

    rerender(ui(false))
    rerender(ui(true))
    expect(
      (screen.getByLabelText('Alert name') as HTMLInputElement).value
    ).toBe('Saved Name')
  })

  it('resets a create-mode draft when the dialog is reopened', () => {
    const queryClient = createQueryClient()
    const ui = (open: boolean) => (
      <QueryClientProvider client={queryClient}>
        <FilterForm open={open} onOpenChange={mockOnOpenChange} />
      </QueryClientProvider>
    )
    const { rerender } = render(ui(true))
    fireEvent.change(screen.getByLabelText('Alert name'), {
      target: { value: 'Abandoned draft' },
    })

    rerender(ui(false))
    rerender(ui(true))
    expect(
      (screen.getByLabelText('Alert name') as HTMLInputElement).value
    ).toBe('')
  })

  it('hydrates entity chips in edit mode when IDs are resolved', async () => {
    // Mock apiRequest to resolve entity IDs to names
    mockApiRequest.mockImplementation((url: string) => {
      if (url === '/artists/1') return Promise.resolve({ id: 1, name: 'Artist One' })
      if (url === '/artists/2') return Promise.resolve({ id: 2, name: 'Artist Two' })
      if (url === '/venues/5') return Promise.resolve({ id: 5, name: 'The Venue' })
      return Promise.resolve({})
    })

    renderWithProviders(
      <FilterForm
        open={true}
        onOpenChange={mockOnOpenChange}
        filter={makeFilter({
          artist_ids: [1, 2],
          venue_ids: [5],
        })}
      />
    )

    // Wait for entity names to be resolved and displayed as chips
    await waitFor(() => {
      expect(screen.getByText('Artist One')).toBeInTheDocument()
    })
    expect(screen.getByText('Artist Two')).toBeInTheDocument()
    expect(screen.getByText('The Venue')).toBeInTheDocument()
  })

  it('pre-populates price field when editing', () => {
    renderWithProviders(
      <FilterForm
        open={true}
        onOpenChange={mockOnOpenChange}
        filter={makeFilter({ price_max_cents: 2500 })}
      />
    )

    const priceInput = screen.getByLabelText('Max Price') as HTMLInputElement
    expect(priceInput.value).toBe('25')
  })

  // ── Form fields ──

  it('renders all form sections', () => {
    renderWithProviders(
      <FilterForm open={true} onOpenChange={mockOnOpenChange} />
    )

    expect(screen.getByLabelText('Alert name')).toBeInTheDocument()
    expect(screen.getByText('Artists')).toBeInTheDocument()
    expect(screen.getByText('Venues')).toBeInTheDocument()
    expect(screen.getByText('Labels')).toBeInTheDocument()
    expect(screen.getByText('Tags (match any)')).toBeInTheDocument()
    expect(screen.getByText('Exclude Tags')).toBeInTheDocument()
    expect(screen.getByLabelText('Max Price')).toBeInTheDocument()
    expect(screen.getByText('Notify via')).toBeInTheDocument()
    expect(screen.getByText('Email')).toBeInTheDocument()
  })

  // ── Validation ──

  it('disables submit when name is empty', () => {
    renderWithProviders(
      <FilterForm open={true} onOpenChange={mockOnOpenChange} />
    )

    expect(
      screen.getByRole('button', { name: 'Create alert' })
    ).toBeDisabled()
  })

  it('disables submit when name is present but no criteria', async () => {
    const user = userEvent.setup()
    renderWithProviders(
      <FilterForm open={true} onOpenChange={mockOnOpenChange} />
    )

    const nameInput = screen.getByLabelText('Alert name')
    await user.type(nameInput, 'My Filter')

    expect(
      screen.getByRole('button', { name: 'Create alert' })
    ).toBeDisabled()
  })

  it('shows criteria warning when name is present but no criteria selected', async () => {
    const user = userEvent.setup()
    renderWithProviders(
      <FilterForm open={true} onOpenChange={mockOnOpenChange} />
    )

    const nameInput = screen.getByLabelText('Alert name')
    await user.type(nameInput, 'My Filter')

    expect(
      screen.getByText(/Add at least one criteria/)
    ).toBeInTheDocument()
  })

  it('enables submit when name and price criteria are provided', async () => {
    const user = userEvent.setup()
    renderWithProviders(
      <FilterForm open={true} onOpenChange={mockOnOpenChange} />
    )

    await user.type(screen.getByLabelText('Alert name'), 'Free Shows')
    await user.type(screen.getByLabelText('Max Price'), '0')

    await waitFor(() => {
      expect(
        screen.getByRole('button', { name: 'Create alert' })
      ).not.toBeDisabled()
    })
  })

  // ── Submit ──

  it('calls createFilter.mutate on submit in create mode', async () => {
    const user = userEvent.setup()
    renderWithProviders(
      <FilterForm open={true} onOpenChange={mockOnOpenChange} />
    )

    await user.type(screen.getByLabelText('Alert name'), 'Free Shows')
    await user.type(screen.getByLabelText('Max Price'), '0')

    await user.click(screen.getByRole('button', { name: 'Create alert' }))

    expect(mockCreateMutate).toHaveBeenCalledWith(
      expect.objectContaining({
        name: 'Free Shows',
        price_max_cents: 0,
        notify_email: false,
      }),
      expect.objectContaining({ onSuccess: expect.any(Function) })
    )
  })

  it('calls updateFilter.mutate on submit in edit mode', async () => {
    const user = userEvent.setup()
    const filter = makeFilter({ id: 7, name: 'Old Name', price_max_cents: 2500 })
    renderWithProviders(
      <FilterForm
        open={true}
        onOpenChange={mockOnOpenChange}
        filter={filter}
      />
    )

    // Change the name
    const nameInput = screen.getByLabelText('Alert name') as HTMLInputElement
    await user.clear(nameInput)
    await user.type(nameInput, 'New Name')

    await user.click(screen.getByRole('button', { name: 'Save Changes' }))

    expect(mockUpdateMutate).toHaveBeenCalledWith(
      expect.objectContaining({
        id: 7,
        name: 'New Name',
      }),
      expect.objectContaining({ onSuccess: expect.any(Function) })
    )
  })

  // ── Not rendered when closed ──

  it('does not render content when open is false', () => {
    renderWithProviders(
      <FilterForm open={false} onOpenChange={mockOnOpenChange} />
    )

    expect(
      screen.queryByText('New custom alert')
    ).not.toBeInTheDocument()
  })

  // ── Notification channels ──

  it('starts with email off and submits email on once switched on', async () => {
    const user = userEvent.setup()
    renderWithProviders(
      <FilterForm open={true} onOpenChange={mockOnOpenChange} />
    )

    const emailSwitch = getEmailSwitch()
    expect(emailSwitch).not.toBeChecked()

    await user.click(emailSwitch)
    await user.type(screen.getByLabelText('Alert name'), 'Free Shows')
    await user.type(screen.getByLabelText('Max Price'), '0')
    await user.click(screen.getByRole('button', { name: 'Create alert' }))

    expect(mockCreateMutate).toHaveBeenCalledWith(
      expect.objectContaining({ notify_email: true }),
      expect.anything()
    )
  })

  it('goes back to email off when reopened for a new alert', async () => {
    const user = userEvent.setup()
    function Harness() {
      const [open, setOpen] = useState(true)
      return (
        <>
          <button onClick={() => setOpen(true)}>Reopen</button>
          <FilterForm open={open} onOpenChange={setOpen} />
        </>
      )
    }
    renderWithProviders(<Harness />)
    await user.click(getEmailSwitch())
    expect(getEmailSwitch()).toBeChecked()

    await user.click(screen.getByRole('button', { name: 'Cancel' }))
    await user.click(screen.getByRole('button', { name: 'Reopen' }))

    expect(getEmailSwitch()).not.toBeChecked()
  })

  // Saving an alert whose stored in-app flag is off must not change that row.
  it('offers no in-app switch and leaves the stored in-app flag alone', async () => {
    const user = userEvent.setup()
    renderWithProviders(
      <FilterForm
        open={true}
        onOpenChange={mockOnOpenChange}
        filter={makeFilter({ notify_in_app: false })}
      />
    )

    expect(screen.queryByText(/in-app/i)).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Save Changes' }))

    expect(mockUpdateMutate).toHaveBeenCalledTimes(1)
    expect(mockUpdateMutate.mock.calls[0][0]).not.toHaveProperty('notify_in_app')
  })

  it('shows the stored email choice when editing', () => {
    renderWithProviders(
      <FilterForm
        open={true}
        onOpenChange={mockOnOpenChange}
        filter={makeFilter({ notify_email: true })}
      />
    )

    expect(getEmailSwitch()).toBeChecked()
  })

  // MultiSelectSearch's blur delay used to be an untracked `setTimeout`, so it
  // still fired ~200ms after unmount and called `setState` into a torn-down
  // React DOM. Under vitest that lands after jsdom teardown and throws
  // `ReferenceError: window is not defined`, failing the whole run.
  it('leaves no pending blur timer behind on unmount', () => {
    vi.useFakeTimers()
    try {
      const { unmount } = renderWithProviders(
        <FilterForm open={true} onOpenChange={mockOnOpenChange} />
      )
      // Baseline-delta rather than an absolute 0: react-query and Radix keep
      // their own timers alive past unmount, which this test is not about.
      const baseline = vi.getTimerCount()
      fireEvent.blur(screen.getByPlaceholderText('Search artists...'))
      expect(vi.getTimerCount()).toBeGreaterThan(baseline)

      unmount()
      expect(vi.getTimerCount()).toBeLessThanOrEqual(baseline)
    } finally {
      vi.useRealTimers()
    }
  })
})
