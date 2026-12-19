import { describe, it, expect, vi, beforeEach } from 'vitest'
import { act, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { setTopBarLinksClipped } from '@/components/layout/nav/topBarFit'
import { TopBarCard } from './TopBarCard'
import {
  answerAsServer,
  cachedShortcuts,
  renderEditor,
  savedRequests,
} from '@/test/navShortcutsEditor'

const apiRequest = vi.fn()
vi.mock('@/lib/api', async importOriginal => ({
  ...(await importOriginal<object>()),
  apiRequest: (...args: unknown[]) => apiRequest(...args),
}))
vi.mock('@/features/auth/hooks/useAuth', async () => ({
  useProfile: (await import('@/test/navShortcutsEditor')).useCachedProfile,
}))
vi.mock('@/lib/context/AuthContext', async () => ({
  useAuthContext: (await import('@/test/navShortcutsEditor')).useEditorViewer,
}))

const AT_SIX = 'Six is the most the top bar holds.'
const CLIPPED = 'Some links do not fit this window and are left off the end.'
const SIDE_NAVIGATION = 'Side navigation is on, so these links are hidden for now.'
const DEFAULT_LINKS = ['Home', 'Shows', 'Radio', 'Artists', 'Graph', 'Atlas']

/** The names of the links on the bar, in bar order. */
function links(): string[] {
  return screen
    .queryAllByRole('button', { name: /^Change / })
    .map(button => button.getAttribute('aria-label')!.replace('Change ', ''))
}

const button = (name: string) => screen.getByRole('button', { name })

/** A row of the open list, by the page it names. */
function row(list: HTMLElement, page: string) {
  return within(list).getByRole('button', { name: new RegExp(`^${page}\\b`) })
}

const openList = () => screen.findByRole('dialog', { name: 'Choose a link' })

beforeEach(() => {
  apiRequest.mockReset()
  apiRequest.mockImplementation(answerAsServer)
  setTopBarLinksClipped(false)
})

describe('TopBarCard', () => {
  it('draws the default links, each with its arrows and its remove button', () => {
    renderEditor(<TopBarCard sideNavigation={false} />, null)

    const bar = screen.getByRole('group', { name: 'Top bar' })
    expect(links()).toEqual(DEFAULT_LINKS)
    expect(within(bar).getAllByRole('button', { name: /^Remove / })).toHaveLength(6)
    expect(button('Move Home left')).toBeDisabled()
    expect(button('Move Atlas right')).toBeDisabled()
    expect(button('Move Shows left')).toBeEnabled()
  })

  it('holds six links at most, and says so', () => {
    renderEditor(<TopBarCard sideNavigation={false} />, null)

    expect(button('Add a link')).toBeDisabled()
    expect(screen.getByText(AT_SIX)).toBeInTheDocument()
  })

  it('removes a link and keeps focus beside where it was', async () => {
    const user = userEvent.setup()
    renderEditor(<TopBarCard sideNavigation={false} />, null)

    await user.click(button('Remove Radio'))

    await waitFor(() => expect(links()).toEqual(['Home', 'Shows', 'Artists', 'Graph', 'Atlas']))
    expect(savedRequests(apiRequest)).toEqual([
      { method: 'PUT', document: { version: 1, top_bar: ['home', 'shows', 'artists', 'graph', 'atlas'] } },
    ])
    // The link that took the removed one's place.
    expect(button('Remove Artists')).toHaveFocus()
    expect(button('Add a link')).toBeEnabled()
    expect(screen.queryByText(AT_SIX)).toBeNull()
    expect(await screen.findByText('Saved')).toBeInTheDocument()
  })

  it('moves focus to the last link when the last one is removed', async () => {
    const user = userEvent.setup()
    renderEditor(<TopBarCard sideNavigation={false} />, null)

    await user.click(button('Remove Atlas'))

    await waitFor(() => expect(links()).toHaveLength(5))
    expect(button('Remove Graph')).toHaveFocus()
  })

  it('stores an empty list, not the default, when the last link is removed', async () => {
    const user = userEvent.setup()
    renderEditor(<TopBarCard sideNavigation={false} />, { version: 1, top_bar: ['atlas'] })

    await user.click(button('Remove Atlas'))

    await waitFor(() => expect(links()).toEqual([]))
    expect(savedRequests(apiRequest)).toEqual([
      { method: 'PUT', document: { version: 1, top_bar: [] } },
    ])
    expect(button('Add a link')).toHaveFocus()
  })

  it('adds a link at the end, and offers no page the bar already has', async () => {
    const user = userEvent.setup()
    renderEditor(<TopBarCard sideNavigation={false} />, { version: 1, top_bar: ['home', 'atlas'] })

    await user.click(button('Add a link'))
    const list = await openList()
    // Nothing to swap with when adding, so the line about swapping is not shown.
    expect(within(list).queryByText('Picking one that is already on your bar swaps the two.')).toBeNull()
    expect(row(list, 'Atlas')).toBeDisabled()
    expect(row(list, 'Atlas')).toHaveTextContent('On your bar')
    await user.click(row(list, 'Venues'))

    await waitFor(() => expect(links()).toEqual(['Home', 'Atlas', 'Venues']))
    expect(savedRequests(apiRequest)).toEqual([
      { method: 'PUT', document: { version: 1, top_bar: ['home', 'atlas', 'venues'] } },
    ])
    await waitFor(() => expect(button('Change Venues')).toHaveFocus())
  })

  it('changes a link, and swaps two when the page picked is already on the bar', async () => {
    const user = userEvent.setup()
    renderEditor(<TopBarCard sideNavigation={false} />, null)

    await user.click(button('Change Radio'))
    await user.click(row(await openList(), 'Venues'))
    await waitFor(() =>
      expect(links()).toEqual(['Home', 'Shows', 'Venues', 'Artists', 'Graph', 'Atlas'])
    )
    await waitFor(() => expect(button('Change Venues')).toHaveFocus())

    await user.click(button('Change Home'))
    const list = await openList()
    expect(within(list).getByText('Picking one that is already on your bar swaps the two.')).toBeInTheDocument()
    // Home is a page the top bar can hold, and here it is the link being changed.
    expect(row(list, 'Home')).toHaveAttribute('aria-current', 'true')
    await user.click(row(list, 'Atlas'))
    await waitFor(() =>
      expect(links()).toEqual(['Atlas', 'Shows', 'Venues', 'Artists', 'Graph', 'Home'])
    )
    expect(savedRequests(apiRequest).at(-1)).toEqual({
      method: 'PUT',
      document: { version: 1, top_bar: ['atlas', 'shows', 'venues', 'artists', 'graph', 'home'] },
    })
  })

  it('moves a link and says where it went', async () => {
    const user = userEvent.setup()
    renderEditor(<TopBarCard sideNavigation={false} />, null)

    await user.click(button('Move Graph left'))

    await waitFor(() =>
      expect(links()).toEqual(['Home', 'Shows', 'Radio', 'Graph', 'Artists', 'Atlas'])
    )
    expect(screen.getByText('Graph moved left, now 4 of 6.')).toBeInTheDocument()
    expect(button('Move Graph left')).toHaveFocus()
  })

  it('resets by dropping the top bar list and keeping the bottom bar list', async () => {
    const user = userEvent.setup()
    const bottom = ['atlas', 'browse', 'radio']
    renderEditor(<TopBarCard sideNavigation={false} />, {
      version: 1,
      bottom_bar: bottom,
      top_bar: ['atlas'],
    })

    await user.click(button('Reset to default'))

    await waitFor(() => expect(links()).toEqual(DEFAULT_LINKS))
    expect(savedRequests(apiRequest)).toEqual([
      { method: 'PUT', document: { version: 1, bottom_bar: bottom } },
    ])
  })

  it('offers Reset for a stored list of no links', () => {
    renderEditor(<TopBarCard sideNavigation={false} />, { version: 1, top_bar: [] })

    expect(links()).toEqual([])
    expect(button('Reset to default')).toBeEnabled()
  })

  it('says the links are hidden while side navigation is on', () => {
    const { rerender } = renderEditor(<TopBarCard sideNavigation />, null)
    expect(screen.getByText(SIDE_NAVIGATION)).toBeInTheDocument()
    // The list is still the person's to change.
    expect(button('Change Shows')).toBeEnabled()

    rerender(<TopBarCard sideNavigation={false} />)
    expect(screen.queryByText(SIDE_NAVIGATION)).toBeNull()
  })

  it('changes nothing until the profile has been read', () => {
    renderEditor(<TopBarCard sideNavigation={false} />, undefined)

    expect(links()).toEqual(DEFAULT_LINKS)
    for (const control of screen.getAllByRole('button')) expect(control).toBeDisabled()
  })

  it('changes nothing while the account stores a document of another version', () => {
    renderEditor(<TopBarCard sideNavigation={false} />, { version: 2, top_bar: ['home', 'atlas'] })

    expect(links()).toEqual(DEFAULT_LINKS)
    for (const control of screen.getAllByRole('button')) expect(control).toBeDisabled()
  })

  it('gives focus back to the link when its list is closed without a choice', async () => {
    const user = userEvent.setup()
    renderEditor(<TopBarCard sideNavigation={false} />, null)

    await user.click(button('Change Shows'))
    await openList()
    await user.keyboard('{Escape}')

    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    await waitFor(() => expect(button('Change Shows')).toHaveFocus())
    expect(apiRequest).not.toHaveBeenCalled()
  })

  it('gives focus back to "Add a link" when its list is closed without a choice', async () => {
    const user = userEvent.setup()
    renderEditor(<TopBarCard sideNavigation={false} />, { version: 1, top_bar: ['home', 'atlas'] })

    await user.click(button('Add a link'))
    await user.click(within(await openList()).getByRole('button', { name: 'Close' }))

    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    await waitFor(() => expect(button('Add a link')).toHaveFocus())
    expect(apiRequest).not.toHaveBeenCalled()
  })

  // A failed save put back under the open list leaves six links again, so
  // "Add a link", which opened the list, is disabled and cannot take focus.
  it('gives focus to the first link when the bar is full again under an open "Add a link" list', async () => {
    const user = userEvent.setup()
    const { client } = renderEditor(<TopBarCard sideNavigation={false} />, null)
    let refuse!: () => void
    const heldSave = new Promise((_resolve, reject) => {
      refuse = () => reject(new Error('refused'))
    })
    apiRequest.mockImplementation((endpoint: string, options: { method: string; body?: string }) =>
      options.method === 'GET' ? answerAsServer(endpoint, options) : heldSave
    )

    // Five links show at once, so "Add a link" opens its list.
    await user.click(button('Remove Atlas'))
    await waitFor(() => expect(button('Add a link')).toBeEnabled())
    await user.click(button('Add a link'))
    const list = await openList()
    await waitFor(() => expect(savedRequests(apiRequest)).toHaveLength(1))
    await act(async () => refuse())
    await waitFor(() => expect(cachedShortcuts(client)).toBeNull())

    await user.click(row(list, 'Venues'))

    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    expect(links()).toEqual(DEFAULT_LINKS)
    expect(savedRequests(apiRequest)).toHaveLength(1)
    await waitFor(() => expect(button('Change Home')).toHaveFocus())
  })

  // After the first click the x under the pointer belongs to the link that
  // took this one's place: a second click there would remove that one too.
  it('removes one link for a double-click on its remove button', async () => {
    const user = userEvent.setup()
    renderEditor(<TopBarCard sideNavigation={false} />, null)

    await user.dblClick(button('Remove Radio'))

    await waitFor(() => expect(links()).toEqual(['Home', 'Shows', 'Artists', 'Graph', 'Atlas']))
    await waitFor(() => expect(screen.getByText('Saved')).toBeInTheDocument())
    expect(savedRequests(apiRequest)).toHaveLength(1)
  })

  it('removes a link for each press of the keyboard, however fast', async () => {
    const user = userEvent.setup()
    renderEditor(<TopBarCard sideNavigation={false} />, null)

    button('Remove Radio').focus()
    await user.keyboard('{Enter}')
    await waitFor(() => expect(button('Remove Artists')).toHaveFocus())
    await user.keyboard('{Enter}')

    await waitFor(() => expect(links()).toEqual(['Home', 'Shows', 'Graph', 'Atlas']))
  })

  it('says links are left off only while the bar is clipping some', () => {
    renderEditor(<TopBarCard sideNavigation={false} />, null)
    expect(screen.queryByText(CLIPPED)).toBeNull()

    act(() => setTopBarLinksClipped(true))
    expect(screen.getByText(CLIPPED)).toBeInTheDocument()

    act(() => setTopBarLinksClipped(false))
    expect(screen.queryByText(CLIPPED)).toBeNull()
  })
})
