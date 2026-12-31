import React from 'react'
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { screen, fireEvent } from '@testing-library/react'
import { renderWithProviders } from '@/test/utils'
import { ProfileFieldNotes } from './ProfileFieldNotes'

vi.mock('next/link', () => ({
  default: ({
    href,
    children,
    ...props
  }: {
    href: string
    children: React.ReactNode
  }) => (
    <a href={href} {...props}>
      {children}
    </a>
  ),
}))

const mockUseUserFieldNotes = vi.fn()

vi.mock('@/features/auth', () => ({
  useUserFieldNotes: (username: string, opts: unknown) =>
    mockUseUserFieldNotes(username, opts),
}))

beforeEach(() => {
  vi.clearAllMocks()
})

// ============================================================================
// ProfileFieldNotes
// ============================================================================

describe('ProfileFieldNotes', () => {
  it('renders note rows titled by show with a body excerpt (no star ratings)', () => {
    mockUseUserFieldNotes.mockReturnValue({
      data: {
        field_notes: [
          {
            id: 1,
            entity_type: 'show',
            entity_id: 9,
            kind: 'field_note',
            user_id: 5,
            author_name: 'alice',
            author_username: 'alice',
            body: 'A wall of sound that rearranged my ribcage.',
            body_html: '<p>A wall of sound that rearranged my ribcage.</p>',
            created_at: '2026-05-18T00:00:00Z',
            updated_at: '2026-05-18T00:00:00Z',
            show_title: 'Just Mustard at Valley Bar',
            show_slug: 'just-mustard-valley-bar',
          },
        ],
        total: 1,
        limit: 5,
        offset: 0,
      },
      error: null,
    })

    renderWithProviders(<ProfileFieldNotes username="alice" />)

    expect(screen.getByText('Field notes & reviews')).toBeInTheDocument()
    expect(
      screen.getByRole('link', { name: 'Just Mustard at Valley Bar' })
    ).toHaveAttribute('href', '/shows/just-mustard-valley-bar#field-notes')
    expect(
      screen.getByText(/wall of sound that rearranged my ribcage/)
    ).toBeInTheDocument()
    // No star ratings by design (2026-06-09 decision).
    expect(screen.queryByText(/★/)).not.toBeInTheDocument()
  })

  it('expands in place via "View all", revealing the fetched notes', () => {
    const field_notes = Array.from({ length: 7 }, (_, i) => ({
      id: i + 1,
      show_slug: `show-${i + 1}`,
      show_title: `Show ${i + 1}`,
      body: 'A wall of sound.',
    }))
    mockUseUserFieldNotes.mockReturnValue({
      data: { field_notes, total: 7 },
      error: null,
    })

    renderWithProviders(<ProfileFieldNotes username="alice" />)
    expect(mockUseUserFieldNotes).toHaveBeenLastCalledWith('alice', {
      limit: 100,
    })
    expect(screen.getAllByRole('link')).toHaveLength(5)
    fireEvent.click(
      screen.getByRole('button', { name: /view all 7 field notes/i })
    )
    expect(screen.getAllByRole('link')).toHaveLength(7)
  })

  it('renders nothing when the user has no field notes', () => {
    mockUseUserFieldNotes.mockReturnValue({
      data: { field_notes: [], total: 0, limit: 5, offset: 0 },
      error: null,
    })
    const { container } = renderWithProviders(
      <ProfileFieldNotes username="alice" />
    )
    expect(container).toBeEmptyDOMElement()
  })

  it('renders nothing on error', () => {
    mockUseUserFieldNotes.mockReturnValue({
      data: undefined,
      error: new Error('boom'),
    })
    const { container } = renderWithProviders(
      <ProfileFieldNotes username="alice" />
    )
    expect(container).toBeEmptyDOMElement()
  })
})
