import React from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderWithProviders } from '@/test/utils'

const { apiRequest } = vi.hoisted(() => ({ apiRequest: vi.fn() }))

vi.mock('@/lib/api', async importOriginal => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  apiRequest,
}))

vi.mock('@/lib/context/AuthContext', () => ({
  useAuthContext: () => ({ user: { id: '7', user_tier: 'contributor' } }),
}))

import { EntityTagList } from './EntityTagList'

const VOTE_FAILED = 'Could not save your vote. Try again.'

const TAGS = ['shoegaze', 'dream pop', 'ska punk', 'slowcore'].map(
  (name, index) => ({
    tag_id: index + 1,
    name,
    slug: name,
    category: 'genre',
    is_official: false,
    upvotes: 1,
    downvotes: 0,
    wilson_score: 1 - index / 10,
    user_vote: name === 'slowcore' ? 1 : 0,
  })
)

let vote: (url: string) => Promise<void>

beforeEach(() => {
  vi.clearAllMocks()
  vote = () => Promise.reject(new Error('HTTP 500'))
  apiRequest.mockImplementation((url: string, init?: { method?: string }) =>
    init?.method ? vote(url) : Promise.resolve({ tags: TAGS })
  )
})

async function renderList(isAuthenticated = true) {
  const user = userEvent.setup()
  renderWithProviders(
    <EntityTagList
      entityType="artist"
      entityId={42}
      isAuthenticated={isAuthenticated}
    />
  )
  const row = await screen.findByTestId('entity-tag-list-desktop-row')
  return { user, row }
}

describe('EntityTagList failed vote', () => {
  it('says the vote was not saved, and stops saying it on the next vote', async () => {
    const { user, row } = await renderList()
    const upvote = within(row).getByRole('button', { name: 'Upvote shoegaze' })
    await user.click(upvote)
    expect(await screen.findByRole('alert')).toHaveTextContent(VOTE_FAILED)

    vote = () => Promise.resolve()
    await user.click(upvote)
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })

  it('says so when taking a vote back fails', async () => {
    const { user, row } = await renderList()
    await user.click(within(row).getByRole('button', { name: 'Upvote slowcore' }))
    expect(await screen.findByRole('alert')).toHaveTextContent(VOTE_FAILED)
  })

  it('reports a failure that lands after a later vote was cast', async () => {
    let failFirst = () => {}
    vote = url =>
      url.includes('/tags/1/')
        ? new Promise((_, reject) => {
            failFirst = () => reject(new Error('HTTP 500'))
          })
        : Promise.resolve()
    const { user, row } = await renderList()
    await user.click(within(row).getByRole('button', { name: 'Upvote shoegaze' }))
    await user.click(within(row).getByRole('button', { name: 'Upvote dream pop' }))
    await waitFor(() =>
      expect(
        apiRequest.mock.calls.filter(([, init]) => init?.method === 'POST')
      ).toHaveLength(2)
    )
    failFirst()
    expect(await screen.findByRole('alert')).toHaveTextContent(VOTE_FAILED)
  })

  it.each(['Close', 'Add tag'])('shows the message inside the sheet the vote was cast in, until %s closes it', async closer => {
    const { user } = await renderList()
    await user.click(screen.getByTestId('entity-tag-list-mobile-show-all'))
    const sheet = await screen.findByTestId('entity-tag-list-mobile-sheet')
    await user.click(within(sheet).getByRole('button', { name: 'Upvote shoegaze' }))
    expect(await within(sheet).findByRole('alert')).toHaveTextContent(VOTE_FAILED)

    await user.click(within(sheet).getByRole('button', { name: closer }))
    await waitFor(() => expect(sheet).not.toBeInTheDocument())
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })
})

describe('EntityTagList sheet opening', () => {
  it.each([true, false])(
    'opens with focus on its title and no card open (signed in: %s)',
    async isAuthenticated => {
      const { user } = await renderList(isAuthenticated)
      await user.click(screen.getByTestId('entity-tag-list-mobile-show-all'))
      await screen.findByTestId('entity-tag-list-mobile-sheet')
      expect(screen.getByRole('heading', { name: /All tags \(4\)/ })).toHaveFocus()
      // Longer than the delay a chip's card opens after.
      await new Promise(resolve => setTimeout(resolve, 200))
      expect(
        document.querySelector('[data-testid^="tag-attribution-card"]')
      ).toBeNull()
    }
  )
})
