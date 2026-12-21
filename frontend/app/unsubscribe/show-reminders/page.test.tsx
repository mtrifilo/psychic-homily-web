import { describe, it, expect, vi, beforeEach } from 'vitest'
import { Activity } from 'react'
import { act, screen, waitFor } from '@testing-library/react'
import { renderWithProviders } from '@/test/utils'
import { apiRequest } from '@/lib/api'
import UnsubscribeShowRemindersPage from './page'

let mockQuery = 'uid=42&sig=signed'
vi.mock('next/navigation', () => ({
  useSearchParams: () => new URLSearchParams(mockQuery),
}))

vi.mock('@/lib/api', async importOriginal => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  apiRequest: vi.fn(),
}))

const mockApiRequest = vi.mocked(apiRequest)

describe('UnsubscribeShowRemindersPage', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockQuery = 'uid=42&sig=signed'
  })

  // StrictMode's mount, unmount, mount runs effect cleanups after the request
  // starts: the link is sent once, and its answer still reaches the page.
  it('unsubscribes once and lands the result under StrictMode', async () => {
    mockApiRequest.mockResolvedValue({ success: true })

    renderWithProviders(<UnsubscribeShowRemindersPage />, { reactStrictMode: true })

    expect(await screen.findByText('Unsubscribed')).toBeInTheDocument()
    expect(mockApiRequest).toHaveBeenCalledTimes(1)
    expect(mockApiRequest).toHaveBeenCalledWith(
      expect.stringContaining('/unsubscribe/show-reminders'),
      expect.objectContaining({
        method: 'POST',
        body: JSON.stringify({ uid: 42, sig: 'signed' }),
      })
    )
  })

  it('lands a refused link under StrictMode', async () => {
    mockApiRequest.mockRejectedValue(
      Object.assign(new Error('invalid signature'), { status: 400 })
    )

    renderWithProviders(<UnsubscribeShowRemindersPage />, { reactStrictMode: true })

    expect(await screen.findByText('Unsubscribe Failed')).toBeInTheDocument()
    expect(mockApiRequest).toHaveBeenCalledTimes(1)
  })

  it('shows "Unsubscribing..." until the answer arrives', async () => {
    mockApiRequest.mockImplementation(() => new Promise(() => {}))

    renderWithProviders(<UnsubscribeShowRemindersPage />)

    expect(await screen.findByText('Unsubscribing...')).toBeInTheDocument()
  })

  // A page the reader left stays mounted in a hidden Activity: its effects
  // are torn down and run again when it is shown.
  it('shows a result that settled while the page was hidden', async () => {
    let answer: (value: unknown) => void = () => {}
    mockApiRequest.mockImplementation(
      () => new Promise(resolve => { answer = resolve })
    )
    const page = <UnsubscribeShowRemindersPage />
    const { rerender } = renderWithProviders(
      <Activity mode="visible">{page}</Activity>
    )
    await waitFor(() => {
      expect(mockApiRequest).toHaveBeenCalledTimes(1)
    })

    rerender(<Activity mode="hidden">{page}</Activity>)
    await act(async () => {
      answer({ success: true })
    })
    rerender(<Activity mode="visible">{page}</Activity>)

    expect(await screen.findByText('Unsubscribed')).toBeInTheDocument()
    expect(mockApiRequest).toHaveBeenCalledTimes(1)
  })

  it.each([['uid=42'], ['sig=signed'], ['']])(
    'sends nothing for a link missing its uid or signature (%s)',
    query => {
      mockQuery = query

      renderWithProviders(<UnsubscribeShowRemindersPage />)

      expect(screen.getByText('Invalid Unsubscribe Link')).toBeInTheDocument()
      expect(mockApiRequest).not.toHaveBeenCalled()
    }
  )
})
