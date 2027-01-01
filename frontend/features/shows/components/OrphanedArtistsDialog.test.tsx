import { describe, it, expect, vi, beforeEach } from 'vitest'
import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { deferred } from '@/test/inflightOrdering'
import { NO_ANSWER_FAILURES } from '@/test/requestFailures'
import { renderWithProviders } from '@/test/utils'
import { ApiError } from '@/lib/errors'
import { OrphanedArtistsDialog } from './OrphanedArtistsDialog'
import type { OrphanedArtist } from '../types'

// --- Mocks ---

// The dialog imports both `apiRequest` and `API_ENDPOINTS` from `@/lib/api`.
// Mock that surface so deletes hit a spy and the endpoint builder is stable.
const mockApiRequest = vi.fn()

vi.mock('@/lib/api', () => ({
  apiRequest: (...args: unknown[]) => mockApiRequest(...args),
  API_ENDPOINTS: {
    ARTISTS: {
      DELETE: (id: string | number) => `/artists/${id}`,
    },
  },
}))

// --- Helpers ---

const GENERIC_DELETE_FAILURE =
  'Some artists could not be deleted. Please try again.'

function makeArtist(overrides: Partial<OrphanedArtist> = {}): OrphanedArtist {
  return {
    id: 1,
    name: 'Orphan A',
    slug: 'orphan-a',
    ...overrides,
  }
}

describe('OrphanedArtistsDialog', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockApiRequest.mockReset()
  })

  describe('rendering', () => {
    it('renders the orphaned artist list', () => {
      const artists = [
        makeArtist({ id: 1, name: 'Orphan A' }),
        makeArtist({ id: 2, name: 'Orphan B' }),
      ]
      renderWithProviders(
        <OrphanedArtistsDialog
          open
          onClose={vi.fn()}
          artists={artists}
        />
      )

      expect(screen.getByText('Orphan A')).toBeInTheDocument()
      expect(screen.getByText('Orphan B')).toBeInTheDocument()
    })

    it('pluralizes the delete button label by artist count', () => {
      const one = [makeArtist({ id: 1 })]
      const { rerender } = renderWithProviders(
        <OrphanedArtistsDialog open onClose={vi.fn()} artists={one} />
      )
      expect(
        screen.getByRole('button', { name: /Delete Artist$/i })
      ).toBeInTheDocument()

      rerender(
        <OrphanedArtistsDialog
          open
          onClose={vi.fn()}
          artists={[makeArtist({ id: 1 }), makeArtist({ id: 2 })]}
        />
      )
      expect(
        screen.getByRole('button', { name: /Delete Artists$/i })
      ).toBeInTheDocument()
    })

    it('does not render dialog content when closed', () => {
      renderWithProviders(
        <OrphanedArtistsDialog
          open={false}
          onClose={vi.fn()}
          artists={[makeArtist()]}
        />
      )
      expect(screen.queryByText('Orphan A')).not.toBeInTheDocument()
    })
  })

  describe('keep all', () => {
    it('closes the dialog and fires onClose without deleting', async () => {
      const user = userEvent.setup()
      const onClose = vi.fn()
      renderWithProviders(
        <OrphanedArtistsDialog
          open
          onClose={onClose}
          artists={[makeArtist()]}
        />
      )

      await user.click(screen.getByRole('button', { name: /Keep All/i }))

      expect(onClose).toHaveBeenCalledTimes(1)
      expect(mockApiRequest).not.toHaveBeenCalled()
    })
  })

  describe('delete', () => {
    it('issues a DELETE per artist, then closes and fires onClose', async () => {
      const user = userEvent.setup()
      const onClose = vi.fn()
      mockApiRequest.mockResolvedValue(undefined)

      const artists = [
        makeArtist({ id: 1, name: 'Orphan A' }),
        makeArtist({ id: 2, name: 'Orphan B' }),
      ]
      renderWithProviders(
        <OrphanedArtistsDialog
          open
          onClose={onClose}
          artists={artists}
        />
      )

      await user.click(screen.getByRole('button', { name: /Delete Artists/i }))

      await waitFor(() =>
        expect(onClose).toHaveBeenCalledTimes(1)
      )
      expect(mockApiRequest).toHaveBeenCalledTimes(2)
      expect(mockApiRequest).toHaveBeenCalledWith('/artists/1', {
        method: 'DELETE',
      })
      expect(mockApiRequest).toHaveBeenCalledWith('/artists/2', {
        method: 'DELETE',
      })
    })

    // The API refuses a non-admin delete of an artist other people have engaged
    // with, and its 403 body is the only explanation: the generic line names no
    // cause, and its advice to try again cannot help with a refusal.
    it('shows the API reason when the delete is refused as forbidden', async () => {
      const user = userEvent.setup()
      const refusal = Object.assign(
        new Error(
          'Cannot delete artist: other people have engaged with it, by saving, ' +
            'tagging or following its comments. Ask an admin to delete it.'
        ),
        { status: 403 }
      )
      mockApiRequest.mockRejectedValue(refusal)

      renderWithProviders(
        <OrphanedArtistsDialog
          open
          onClose={vi.fn()}
          artists={[makeArtist()]}
        />
      )

      await user.click(screen.getByRole('button', { name: /Delete Artist/i }))

      expect(
        await screen.findByText(/other people have engaged with it/i)
      ).toBeInTheDocument()
      expect(
        screen.queryByText(GENERIC_DELETE_FAILURE)
      ).not.toBeInTheDocument()
    })

    it('shows the API reason when the artist has records by now', async () => {
      const user = userEvent.setup()
      const reason = 'Cannot delete artist: it still has releases and labels'
      mockApiRequest.mockRejectedValue(
        Object.assign(new Error(reason), { status: 409 })
      )
      const onClose = vi.fn()

      renderWithProviders(
        <OrphanedArtistsDialog
          open
          onClose={onClose}
          artists={[makeArtist()]}
        />
      )

      await user.click(screen.getByRole('button', { name: /Delete Artist/i }))

      expect(await screen.findByText(reason)).toBeInTheDocument()
      expect(
        screen.queryByText(GENERIC_DELETE_FAILURE)
      ).not.toBeInTheDocument()
      expect(onClose).not.toHaveBeenCalled()
    })

    // Every failure that is no refusal gets the generic line: those messages are
    // written for an operator (they carry request ids and internal detail), not
    // for the person looking at this dialog.
    it.each([
      ...NO_ANSWER_FAILURES,
      [
        'a 500',
        new ApiError('Failed to delete artist (request_id: abc123)', {
          status: 500,
        }),
      ],
      ['a 404', new ApiError('Artist not found', { status: 404 })],
    ])('shows the generic line and stays open after %s', async (_, failure) => {
      const user = userEvent.setup()
      const onClose = vi.fn()
      mockApiRequest.mockRejectedValue(failure)

      renderWithProviders(
        <OrphanedArtistsDialog
          open
          onClose={onClose}
          artists={[makeArtist()]}
        />
      )

      await user.click(screen.getByRole('button', { name: /Delete Artist/i }))

      expect(await screen.findByText(GENERIC_DELETE_FAILURE)).toBeInTheDocument()
      expect(screen.queryByText(failure.message)).not.toBeInTheDocument()
      expect(onClose).not.toHaveBeenCalled()
    })

    // A mixed result is routine now that one orphan can be refused with 403
    // while the rest delete cleanly. The deletes that committed must not be
    // re-issued on a second click: those artists are gone, so the retry would
    // 404 and the 404 would replace the real reason with the generic line.
    it('does not re-delete artists that already succeeded after a partial failure', async () => {
      const user = userEvent.setup()
      const onClose = vi.fn()
      const refusal = Object.assign(
        new Error('Cannot delete artist: other people have engaged with it.'),
        { status: 403 }
      )
      mockApiRequest.mockImplementation((endpoint: string) =>
        endpoint === '/artists/2'
          ? Promise.reject(refusal)
          : Promise.resolve(undefined)
      )

      renderWithProviders(
        <OrphanedArtistsDialog
          open
          onClose={onClose}
          artists={[
            makeArtist({ id: 1, name: 'Orphan A' }),
            makeArtist({ id: 2, name: 'Orphan B' }),
          ]}
        />
      )

      await user.click(screen.getByRole('button', { name: /Delete Artists/i }))

      expect(
        await screen.findByText(/other people have engaged with it/i)
      ).toBeInTheDocument()
      // The dialog stays open on a partial failure and does not claim completion.
      expect(onClose).not.toHaveBeenCalled()

      mockApiRequest.mockClear()
      await user.click(screen.getByRole('button', { name: /Delete Artists/i }))

      expect(mockApiRequest).toHaveBeenCalledTimes(1)
      expect(mockApiRequest).toHaveBeenCalledWith('/artists/2', {
        method: 'DELETE',
      })
    })

    // A refusal left in state would greet the user again if the same instance
    // opens for a different set of orphans.
    it('clears a previous failure when the dialog is closed', async () => {
      const user = userEvent.setup()
      const refusal = Object.assign(
        new Error('Cannot delete artist: other people have engaged with it.'),
        { status: 403 }
      )
      mockApiRequest.mockRejectedValue(refusal)

      renderWithProviders(
        <OrphanedArtistsDialog
          open
          onClose={vi.fn()}
          artists={[makeArtist()]}
        />
      )

      await user.click(screen.getByRole('button', { name: /Delete Artist/i }))
      expect(
        await screen.findByText(/other people have engaged with it/i)
      ).toBeInTheDocument()

      await user.click(screen.getByRole('button', { name: /Keep All/i }))

      await waitFor(() =>
        expect(
          screen.queryByText(/other people have engaged with it/i)
        ).not.toBeInTheDocument()
      )
    })

    it('stays open while a delete is in flight, and completes once', async () => {
      const user = userEvent.setup()
      const onClose = vi.fn()
      const request = deferred<void>()
      mockApiRequest.mockReturnValue(request.promise)
      renderWithProviders(
        <OrphanedArtistsDialog
          open
          onClose={onClose}
          artists={[makeArtist()]}
        />
      )

      await user.click(screen.getByRole('button', { name: /Delete Artist/i }))
      await user.keyboard('{Escape}')
      expect(onClose).not.toHaveBeenCalled()

      request.resolve()
      await waitFor(() => expect(onClose).toHaveBeenCalledTimes(1))
    })

    it('disables both buttons while a delete is in flight', async () => {
      const user = userEvent.setup()
      const request = deferred<void>()
      mockApiRequest.mockReturnValue(request.promise)

      renderWithProviders(
        <OrphanedArtistsDialog
          open
          onClose={vi.fn()}
          artists={[makeArtist()]}
        />
      )

      await user.click(screen.getByRole('button', { name: /Delete Artist/i }))

      await waitFor(() =>
        expect(
          screen.getByRole('button', { name: /Deleting/i })
        ).toBeDisabled()
      )
      expect(screen.getByRole('button', { name: /Keep All/i })).toBeDisabled()

      request.resolve()
    })
  })
})
