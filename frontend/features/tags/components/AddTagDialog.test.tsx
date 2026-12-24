import React from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderWithProviders } from '@/test/utils'
import type { TagListItem } from '../types'

const { apiRequest } = vi.hoisted(() => ({ apiRequest: vi.fn() }))

vi.mock('@/lib/api', async importOriginal => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  apiRequest,
}))

let userTier = 'contributor'
vi.mock('@/lib/context/AuthContext', () => ({
  useAuthContext: () => ({ user: { id: '7', user_tier: userTier } }),
}))

import { AddTagDialog } from './EntityTagList'

function result(
  id: number,
  name: string,
  overrides: Partial<TagListItem> = {}
): TagListItem {
  return {
    id,
    name,
    slug: `tag-${id}`,
    category: 'genre',
    is_official: false,
    usage_count: 1,
    created_at: '',
    ...overrides,
  }
}

const INDIE_ROCK = result(1, 'indie rock')
const INDIE = result(2, 'indie')
const INDIE_POP = result(3, 'indie pop')

let search: (query: string) => Promise<{ tags: TagListItem[] }>
let appliedIds: number[]

function answers(...tags: TagListItem[]) {
  search = async () => ({ tags })
}

/** The bodies sent to add a tag, in order. */
function added() {
  return apiRequest.mock.calls
    .filter(([, init]) => init?.method === 'POST')
    .map(([, init]) => JSON.parse(init.body))
}

beforeEach(() => {
  vi.clearAllMocks()
  userTier = 'contributor'
  appliedIds = []
  answers(INDIE_ROCK, INDIE, INDIE_POP)
  apiRequest.mockImplementation((url: string, init?: { method?: string }) => {
    if (init?.method === 'POST') return Promise.resolve()
    if (url.includes('/search')) {
      return search(new URL(url, 'http://x').searchParams.get('q') ?? '')
    }
    return Promise.resolve({
      tags: appliedIds.map(tag_id => ({ tag_id, name: `applied ${tag_id}` })),
    })
  })
})

async function type(text: string) {
  const user = userEvent.setup()
  renderWithProviders(
    <AddTagDialog entityType="artist" entityId={42} open onOpenChange={vi.fn()} />
  )
  const field = screen.getByRole('combobox')
  await user.type(field, text)
  return { user, field }
}

const findOption = (name: RegExp) =>
  screen.findByRole('option', { name }, { timeout: 3000 })
const createButton = () => screen.queryByRole('button', { name: /^Create/ })
// Scoped to the results: the Create category select has options of its own.
const highlighted = () =>
  within(screen.getByRole('listbox', { name: 'Tags' }))
    .queryAllByRole('option', { selected: true })
    .map(o => o.id)

describe('AddTagDialog Enter', () => {
  it('adds the exact match, not the first result', async () => {
    const { user } = await type('Indie')
    await findOption(/indie rock/)
    await user.keyboard('{Enter}')
    await waitFor(() => expect(added()).toEqual([{ tag_id: 2 }]))
  })

  it('adds the tag whose alias was typed', async () => {
    answers(INDIE_ROCK, result(9, 'rap', { matched_via_alias: 'hip-hop' }))
    const { user } = await type('hip hop')
    await findOption(/rap/)
    await user.keyboard('{Enter}')
    await waitFor(() => expect(added()).toEqual([{ tag_id: 9 }]))
  })

  it('adds the exact match when pressed before the results arrive', async () => {
    const { user } = await type('indie')
    await user.keyboard('{Enter}')
    await waitFor(() => expect(added()).toEqual([{ tag_id: 2 }]))
  })

  it('forgets an early press once the text is edited', async () => {
    let answer = () => {}
    search = () =>
      new Promise(resolve => {
        answer = () => resolve({ tags: [INDIE] })
      })
    const { user } = await type('indie')
    await user.keyboard('{Enter}x{Backspace}')
    answer()
    await findOption(/indie/)
    await act(() => new Promise(resolve => setTimeout(resolve, 20)))
    expect(added()).toEqual([])
  })

  it('does nothing on a partial match', async () => {
    const { user } = await type('ind')
    await findOption(/indie rock/)
    await user.keyboard('{Enter}')
    expect(added()).toEqual([])
  })

  it('does not create a tag when nothing matches', async () => {
    answers()
    const { user } = await type('brand new')
    await screen.findByText('No matching tags found.', undefined, { timeout: 3000 })
    await user.keyboard('{Enter}')
    expect(added()).toEqual([])
  })
})

describe('AddTagDialog arrow keys', () => {
  it('highlights nothing until one is pressed, then Enter adds the highlighted tag', async () => {
    const { user, field } = await type('ind')
    await findOption(/indie rock/)
    expect(highlighted()).toEqual([])
    expect(field).not.toHaveAttribute('aria-activedescendant')

    await user.keyboard('{ArrowDown}{ArrowDown}{ArrowDown}')
    const last = await findOption(/indie pop/)
    expect(highlighted()).toEqual([last.id])
    expect(field).toHaveAttribute('aria-activedescendant', last.id)
    expect(field).toHaveFocus()

    await user.keyboard('{Enter}')
    await waitFor(() => expect(added()).toEqual([{ tag_id: 3 }]))
  })

  it('wraps at both ends', async () => {
    const { user } = await type('ind')
    const first = await findOption(/indie rock/)
    const last = await findOption(/indie pop/)
    await user.keyboard('{ArrowUp}')
    expect(highlighted()).toEqual([last.id])
    await user.keyboard('{ArrowDown}')
    expect(highlighted()).toEqual([first.id])
    await user.keyboard('{ArrowUp}')
    expect(highlighted()).toEqual([last.id])
  })

  it('takes the arrow choice over the exact match', async () => {
    const { user } = await type('indie')
    await findOption(/indie rock/)
    await user.keyboard('{ArrowDown}{Enter}')
    await waitFor(() => expect(added()).toEqual([{ tag_id: 1 }]))
  })

  it('drops the highlight when the text changes', async () => {
    const { user } = await type('ind')
    await findOption(/indie rock/)
    await user.keyboard('{ArrowDown}')
    expect(highlighted()).toHaveLength(1)
    await user.keyboard('x{Enter}')
    expect(highlighted()).toEqual([])
    expect(added()).toEqual([])
  })

  it.each([{ isComposing: true }, { keyCode: 229 }])(
    'leaves the keys to an input method that is composing (%o)',
    async composing => {
    const { field } = await type('indie')
    await findOption(/indie rock/)
    fireEvent.keyDown(field, { key: 'ArrowDown', ...composing })
    fireEvent.keyDown(field, { key: 'Enter', ...composing })
    // The request leaves a tick after the key that asked for it.
    await act(() => new Promise(resolve => setTimeout(resolve, 20)))
    expect(highlighted()).toEqual([])
    expect(added()).toEqual([])
  })
})

describe('AddTagDialog Create', () => {
  it('is offered beside partial matches', async () => {
    const { user } = await type('ind')
    await findOption(/indie rock/)
    await user.click(createButton()!)
    await waitFor(() =>
      expect(added()).toEqual([{ tag_name: 'ind', category: 'genre' }])
    )
  })

  it('is not offered on an exact match', async () => {
    await type('INDIE')
    await findOption(/indie rock/)
    expect(createButton()).not.toBeInTheDocument()
  })

  it('cannot be pressed before the results answer the text', async () => {
    const { user } = await type('ind')
    await findOption(/indie rock/)
    expect(createButton()).toBeEnabled()
    await user.keyboard('i')
    expect(createButton()).toBeDisabled()
  })

  it('is not offered to someone who may not create tags', async () => {
    userTier = 'new_user'
    await type('ind')
    await findOption(/indie rock/)
    expect(createButton()).not.toBeInTheDocument()
  })
})

describe('AddTagDialog with a tag already applied', () => {
  it('says so beside other matches and adds nothing on Enter', async () => {
    appliedIds = [INDIE.id]
    const { user } = await type('indie')
    await findOption(/indie rock/)
    expect(
      screen.getByTestId('tag-autocomplete-already-applied')
    ).toHaveTextContent('is already applied to this artist.')
    expect(createButton()).not.toBeInTheDocument()
    await user.keyboard('{Enter}')
    expect(added()).toEqual([])
  })

  it('still offers Create when it only partly matches', async () => {
    answers(INDIE_ROCK)
    appliedIds = [INDIE_ROCK.id]
    await type('indie')
    await screen.findByTestId('tag-autocomplete-already-applied', undefined, {
      timeout: 3000,
    })
    expect(createButton()).toBeEnabled()
  })
})

describe('AddTagDialog when the search fails', () => {
  it('says so instead of reporting no matches, and searches again on request', async () => {
    search = () => Promise.reject(new Error('HTTP 500'))
    const { user, field } = await type('indie')
    await user.keyboard('{Enter}')
    const alert = await screen.findByRole('alert', undefined, { timeout: 3000 })
    expect(alert).toHaveTextContent(/^Could not search tags\. Try again\.$/)
    expect(screen.queryByText('No matching tags found.')).not.toBeInTheDocument()
    expect(createButton()).not.toBeInTheDocument()

    await user.keyboard('{Enter}')
    expect(added()).toEqual([])

    answers(INDIE)
    await user.click(screen.getByRole('button', { name: 'Try again.' }))
    await findOption(/indie/)
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    expect(field).toHaveFocus()
    // Enter was pressed before and during the failure. Neither press may add
    // the tag now that the search works.
    await act(() => new Promise(resolve => setTimeout(resolve, 20)))
    expect(added()).toEqual([])
  })
})
