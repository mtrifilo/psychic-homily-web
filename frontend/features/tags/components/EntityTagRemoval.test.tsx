import React from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { act, createEvent, fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createTestQueryClient, renderWithProviders } from '@/test/utils'
import type { EntityTag } from '../types'

const { apiRequest, navigate } = vi.hoisted(() => ({
  apiRequest: vi.fn(),
  navigate: vi.fn(),
}))

// Like the real next/link, this navigates from its own click handler unless the
// event was already prevented by then. A plain anchor would let a handler above
// it prevent the event too late and still pass.
vi.mock('next/link', () => ({
  default: ({ href, children, ...props }: { href: string; children: React.ReactNode }) => (
    <a
      href={href}
      {...props}
      onClick={event => {
        if (event.defaultPrevented) return
        event.preventDefault()
        navigate(href)
      }}
    >
      {children}
    </a>
  ),
}))

vi.mock('@/lib/api', async importOriginal => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  apiRequest,
}))

type Viewer = { id: string; is_admin?: boolean; user_tier?: string } | null
let viewer: Viewer = null
vi.mock('@/lib/context/AuthContext', () => ({
  useAuthContext: () => ({ user: viewer, isAuthenticated: Boolean(viewer) }),
}))

import { EntityTagList } from './EntityTagList'

const ADDER_ID = 7
const ADDER: Viewer = { id: '7', user_tier: 'new_user' }
const STRANGER: Viewer = { id: '8', user_tier: 'contributor' }
const TRUSTED: Viewer = { id: '9', user_tier: 'trusted_contributor' }
const AMBASSADOR: Viewer = { id: '10', user_tier: 'local_ambassador' }
const ADMIN: Viewer = { id: '11', user_tier: 'new_user', is_admin: true }

function makeTag(overrides: Partial<EntityTag> = {}): EntityTag {
  return {
    tag_id: 1,
    name: 'ska punk',
    slug: 'ska-punk',
    category: 'genre',
    is_official: false,
    upvotes: 1,
    downvotes: 3,
    wilson_score: 0.5,
    user_vote: 0,
    added_by_user_id: ADDER_ID,
    added_by_username: 'tapehiss',
    added_at: null,
    ...overrides,
  }
}

const OTHER_TAG = makeTag({
  tag_id: 2,
  name: 'shoegaze',
  slug: 'shoegaze',
  wilson_score: 0.1,
})

let serverTags: EntityTag[] = []
let answerDelete: () => Promise<void>

function httpError(status: number) {
  return Object.assign(new Error(`HTTP ${status}`), { status })
}

function deleteCalls() {
  return apiRequest.mock.calls.filter(([, init]) => init?.method === 'DELETE')
}

function setCoarsePointer(isCoarse: boolean) {
  Object.defineProperty(window, 'matchMedia', {
    writable: true,
    value: vi.fn().mockImplementation((query: string) => ({
      matches: query === '(pointer: coarse)' && isCoarse,
      media: query,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    })),
  })
}

beforeEach(() => {
  vi.clearAllMocks()
  setCoarsePointer(false)
  viewer = ADDER
  serverTags = [makeTag(), OTHER_TAG]
  answerDelete = async () => {
    serverTags = serverTags.filter(tag => tag.tag_id !== 1)
  }
  apiRequest.mockImplementation((_url: string, init?: { method?: string }) =>
    init?.method === 'DELETE'
      ? answerDelete()
      : Promise.resolve({ tags: serverTags })
  )
})

type ListProps = Partial<React.ComponentProps<typeof EntityTagList>>

async function renderList(props: ListProps = {}) {
  const user = userEvent.setup()
  const queryClient = createTestQueryClient()
  renderWithProviders(
    <main id="main-content">
      <input aria-label="elsewhere" />
      <EntityTagList
        entityType="artist"
        entityId={42}
        isAuthenticated={Boolean(viewer)}
        {...props}
      />
    </main>,
    { queryClient }
  )
  const row = await screen.findByTestId('entity-tag-list-desktop-row')
  return { user, row, queryClient }
}

const chip = (row: HTMLElement, name = 'ska punk') =>
  within(row).getByRole('group', { name: `${name} tag details` })

async function openCard(props: ListProps = {}) {
  const { user, row, queryClient } = await renderList(props)
  await user.click(chip(row))
  const card = await screen.findByTestId('tag-attribution-card-1')
  return { user, row, card, queryClient }
}

async function openQuestion(props: ListProps = {}) {
  const { user, row, card, queryClient } = await openCard(props)
  await user.click(within(card).getByRole('button', { name: 'Remove tag' }))
  const question = await screen.findByRole('dialog', {
    name: `Remove ska punk from this ${props.entityType ?? 'artist'}?`,
  })
  return { user, row, question, queryClient }
}

describe('who is offered "Remove tag"', () => {
  const crew = { category: 'crew' }
  it.each<[string, Viewer, Partial<EntityTag>, ListProps, boolean]>([
    ['the user who added it', ADDER, {}, {}, true],
    ['another user', STRANGER, {}, {}, false],
    ['a trusted contributor who did not add it', TRUSTED, {}, {}, false],
    ['an admin', ADMIN, {}, {}, true],
    ['a signed-out visitor', null, {}, {}, false],
    ['the creator of the collection', STRANGER, {}, { entityType: 'collection', isCollectionCreator: true }, true],
    ['another user on a collection', STRANGER, {}, { entityType: 'collection' }, false],
    ['the adder of a crew tag, below the tier', ADDER, crew, {}, false],
    ['a collection creator below the tier, on a crew tag', STRANGER, crew, { entityType: 'collection', isCollectionCreator: true }, false],
    ['a trusted contributor, on a crew tag', TRUSTED, crew, {}, true],
    ['a local ambassador, on a crew tag', AMBASSADOR, crew, {}, true],
    ['an admin, on a crew tag', ADMIN, crew, {}, true],
  ])('%s', async (_who, who, tag, props, offered) => {
    viewer = who
    serverTags = [makeTag(tag)]
    const { card } = await openCard(props)
    expect(
      within(card).queryAllByRole('button', { name: 'Remove tag' })
    ).toHaveLength(offered ? 1 : 0)
  })
})

describe('the question', () => {
  it.each([
    [1, 3, 'Its 4 votes will be deleted too.'],
    [1, 0, 'Its 1 vote will be deleted too.'],
  ])('%i up and %i down reads "%s"', async (upvotes, downvotes, line) => {
    serverTags = [makeTag({ upvotes, downvotes })]
    const { question } = await openQuestion()
    expect(question).toHaveAccessibleDescription(line)
  })

  it('is still asked, with no votes line, when there are no votes', async () => {
    serverTags = [makeTag({ upvotes: 0, downvotes: 0 })]
    const { question } = await openQuestion()
    expect(question).not.toHaveTextContent(/vote/)
    expect(deleteCalls()).toHaveLength(0)
  })

  it.each(['show', 'venue', 'release', 'label', 'festival', 'collection'])(
    'names a %s page',
    async entityType => {
      const { question } = await openQuestion({ entityType })
      expect(question).toBeInTheDocument()
    }
  )

  it('stays open when the pointer leaves and when a press lands outside', async () => {
    const { user, question } = await openQuestion()
    await user.unhover(question)
    await user.click(document.body)
    // Past the hover card's 80ms close delay.
    await act(() => new Promise(resolve => setTimeout(resolve, 150)))
    expect(question).toBeInTheDocument()
  })

  it('stays open when a refetch sorts its tag past the visible cut', async () => {
    const others = [2, 3, 4, 5, 6].map(id =>
      makeTag({ tag_id: id, name: `tag ${id}`, slug: `tag-${id}`, wilson_score: 0.4 })
    )
    serverTags = [makeTag(), ...others]
    const { row, question, queryClient } = await openQuestion()
    serverTags = [makeTag({ wilson_score: 0, downvotes: 4 }), ...others]
    await act(() => queryClient.invalidateQueries())
    await waitFor(() => expect(question).toHaveTextContent('Its 5 votes'))
    expect(chip(row)).toBeInTheDocument()
  })

  it('Cancel deletes nothing and goes back to the card', async () => {
    const { user, row, question } = await openQuestion()
    await user.click(within(question).getByRole('button', { name: 'Cancel' }))
    expect(question).not.toBeInTheDocument()
    expect(await screen.findByTestId('tag-attribution-card-1')).toBeInTheDocument()
    expect(chip(row)).toHaveFocus()
    expect(deleteCalls()).toHaveLength(0)
  })
})

describe('removing', () => {
  const confirm = async (props: ListProps = {}) => {
    const opened = await openQuestion(props)
    await opened.user.click(
      within(opened.question).getByRole('button', { name: 'Remove tag' })
    )
    return opened
  }

  it('takes the chip out of the list and focuses the list heading', async () => {
    const { row } = await confirm()
    await waitFor(() =>
      expect(within(row).queryByText('ska punk')).not.toBeInTheDocument()
    )
    expect(deleteCalls()[0][0]).toMatch(/\/entities\/artist\/42\/tags\/1$/)
    expect(within(row).getByText('shoegaze')).toBeInTheDocument()
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(screen.getByRole('heading', { name: 'Tags' })).toHaveFocus()
  })

  it('takes the chip out even when the refetch behind it never answers', async () => {
    answerDelete = async () => {
      apiRequest.mockImplementation(() => new Promise(() => {}))
    }
    const { row } = await confirm()
    await waitFor(() =>
      expect(within(row).queryByText('ska punk')).not.toBeInTheDocument()
    )
  })

  it('leaves focus alone when the viewer has moved on while it ran', async () => {
    let finish = () => {}
    answerDelete = () =>
      new Promise(resolve => {
        finish = resolve
      })
    const { user, row } = await confirm()
    const elsewhere = screen.getByRole('textbox', { name: 'elsewhere' })
    await user.click(elsewhere)
    serverTags = [OTHER_TAG]
    await act(async () => finish())
    await waitFor(() =>
      expect(within(row).queryByText('ska punk')).not.toBeInTheDocument()
    )
    expect(elsewhere).toHaveFocus()
  })

  it('rereads the tags when the server refuses', async () => {
    answerDelete = async () => {
      throw httpError(403)
    }
    const { question } = await confirm()
    expect(await within(question).findByRole('alert')).toBeInTheDocument()
    await waitFor(() => {
      const reads = apiRequest.mock.calls.filter(([, init]) => !init)
      expect(reads).toHaveLength(2)
    })
  })

  it('focuses the main region when the last tag takes the section with it', async () => {
    serverTags = [makeTag()]
    await confirm()
    await waitFor(() =>
      expect(screen.queryByRole('heading', { name: 'Tags' })).not.toBeInTheDocument()
    )
    expect(screen.getByRole('main')).toHaveFocus()
  })

  it('counts a tag already gone on the server as removed and refetches', async () => {
    answerDelete = async () => {
      serverTags = [OTHER_TAG]
      throw httpError(404)
    }
    const { row } = await confirm()
    await waitFor(() =>
      expect(within(row).queryByText('ska punk')).not.toBeInTheDocument()
    )
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    await waitFor(() => {
      const reads = apiRequest.mock.calls.filter(([, init]) => !init)
      expect(reads).toHaveLength(2)
    })
  })

  it('says so and keeps the tag on failure, and a retry can succeed', async () => {
    const succeed = answerDelete
    answerDelete = async () => {
      throw httpError(500)
    }
    const { user, row, question } = await confirm()
    expect(await within(question).findByRole('alert')).toHaveTextContent(
      'Could not remove ska punk. It is still on this artist.'
    )
    expect(chip(row)).toBeInTheDocument()

    answerDelete = succeed
    await user.click(within(question).getByRole('button', { name: 'Remove tag' }))
    await waitFor(() =>
      expect(within(row).queryByText('ska punk')).not.toBeInTheDocument()
    )
  })

  it('sends one request however often it is pressed while pending', async () => {
    answerDelete = () => new Promise(() => {})
    const { user, question } = await confirm()
    await user.click(within(question).getByRole('button', { name: 'Remove tag' }))
    await user.keyboard('{Escape}')
    expect(deleteCalls()).toHaveLength(1)
    expect(question).toBeInTheDocument()
  })
})

describe('by keyboard', () => {
  it('reaches Remove tag from the chip, starts on Cancel, and removes', async () => {
    const { user, row } = await renderList()
    act(() => chip(row).focus())
    const card = await screen.findByTestId('tag-attribution-card-1')
    act(() => within(row).getByRole('button', { name: 'Downvote ska punk' }).focus())
    await user.tab()
    expect(within(card).getByRole('button', { name: 'Remove tag' })).toHaveFocus()

    await user.keyboard('{Enter}')
    const question = await screen.findByRole('dialog')
    expect(within(question).getByRole('button', { name: 'Cancel' })).toHaveFocus()

    await user.tab({ shift: true })
    expect(within(question).getByRole('button', { name: 'Remove tag' })).toHaveFocus()
    await user.keyboard('{Enter}')
    await waitFor(() =>
      expect(within(row).queryByText('ska punk')).not.toBeInTheDocument()
    )
  })

  it('Shift+Tab goes back from the card to the chip', async () => {
    const { user, row, card } = await openCard()
    act(() => within(card).getByRole('button', { name: 'Remove tag' }).focus())
    await user.tab({ shift: true })
    expect(within(row).getByRole('button', { name: 'Downvote ska punk' })).toHaveFocus()
  })

  it('Tab from the card closes it and carries on from the chip', async () => {
    const { row, card } = await openCard()
    const removeButton = within(card).getByRole('button', { name: 'Remove tag' })
    act(() => removeButton.focus())
    const tab = createEvent.keyDown(removeButton, { key: 'Tab' })
    fireEvent(removeButton, tab)
    // The browser moves on from here only if the key was left alone.
    expect(tab.defaultPrevented).toBe(false)
    expect(within(row).getByRole('button', { name: 'Downvote ska punk' })).toHaveFocus()
    // Past the 120ms open delay a refocus of the chip would start.
    await act(() => new Promise(resolve => setTimeout(resolve, 200)))
    expect(card).not.toBeInTheDocument()
  })

  it('Escape in the card closes it and returns to the chip', async () => {
    const { user, row, card } = await openCard()
    act(() => within(card).getByRole('button', { name: 'Remove tag' }).focus())
    await user.keyboard('{Escape}')
    expect(chip(row)).toHaveFocus()
    await act(() => new Promise(resolve => setTimeout(resolve, 200)))
    expect(card).not.toBeInTheDocument()
  })

  it('Escape answers the question with Cancel', async () => {
    const { user, row, question } = await openQuestion()
    await user.keyboard('{Escape}')
    expect(question).not.toBeInTheDocument()
    expect(chip(row)).toHaveFocus()
    expect(deleteCalls()).toHaveLength(0)
  })
})

describe('on a phone', () => {
  it('opens the card on the first tap of a chip and navigates on the second', async () => {
    setCoarsePointer(true)
    const { user, row } = await renderList()
    const link = within(row).getByRole('link', { name: 'ska punk' })
    await user.click(link)
    expect(await screen.findByTestId('tag-attribution-card-1')).toBeInTheDocument()
    expect(navigate).not.toHaveBeenCalled()
    await user.click(link)
    expect(navigate).toHaveBeenCalledWith('/tags/ska-punk')
  })

  it('removes from the "Show all tags" sheet and focuses its title', async () => {
    setCoarsePointer(true)
    serverTags = [
      makeTag({ wilson_score: 0 }),
      ...[2, 3, 4].map(id =>
        makeTag({ tag_id: id, name: `tag ${id}`, slug: `tag-${id}` })
      ),
    ]
    const { user } = await renderList()
    await user.click(screen.getByTestId('entity-tag-list-mobile-show-all'))
    const sheet = await screen.findByTestId('entity-tag-list-mobile-sheet')
    await user.click(within(sheet).getByRole('link', { name: 'ska punk' }))
    const card = await screen.findByTestId('tag-attribution-card-1')
    const ask = within(card).getByRole('button', { name: 'Remove tag' })
    act(() => ask.focus())
    expect(ask).toHaveFocus()
    await user.click(ask)
    const question = await screen.findByTestId('tag-remove-question-1')
    fireEvent.pointerDown(document.querySelector('[data-slot="sheet-overlay"]')!)
    expect(question).toBeInTheDocument()
    expect(sheet).toBeInTheDocument()
    await user.click(within(question).getByRole('button', { name: 'Remove tag' }))
    await waitFor(() =>
      expect(within(sheet).queryByText('ska punk')).not.toBeInTheDocument()
    )
    expect(within(sheet).getByRole('heading', { name: /All tags/ })).toHaveFocus()
  })
})
