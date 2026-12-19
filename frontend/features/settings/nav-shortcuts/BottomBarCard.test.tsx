import { describe, it, expect, vi, beforeEach } from 'vitest'
import { act, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { NavShortcutsDocument } from '@/components/layout/nav/navShortcuts'
import { BottomBarCard } from './BottomBarCard'
import {
  answerAsServer, cachedShortcuts, refuseNextSave, renderEditor, savedOnAnotherDevice, savedRequests,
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

const FAILURE = 'Could not save your change. The bar is back to how it was.'
const TOP_LIST = ['home', 'atlas']

/** The names of the three tabs a person chooses, in bar order. */
function chosenTabs(): string[] {
  return screen
    .getAllByRole('button', { name: /^Change / })
    .map(button => button.getAttribute('aria-label')!.replace('Change ', ''))
}

const button = (name: string) => screen.getByRole('button', { name })

/** Open the list of pages for one tab. */
async function openListFor(user: ReturnType<typeof userEvent.setup>, tab: string) {
  await user.click(button(`Change ${tab}`))
  return screen.findByRole('dialog', { name: 'Choose a tab' })
}

/** A row of the open list, by the page it names. */
function row(list: HTMLElement, page: string) {
  return within(list).getByRole('button', { name: new RegExp(`^${page}\\b`) })
}

beforeEach(() => {
  apiRequest.mockReset()
  apiRequest.mockImplementation(answerAsServer)
})

describe('BottomBarCard', () => {
  it('draws the bar: Home and Account fixed, the three tabs between them as buttons', () => {
    renderEditor(<BottomBarCard />, null)

    const bar = screen.getByRole('group', { name: 'Bottom bar' })
    expect(within(bar).getByText('Home, always first')).toBeInTheDocument()
    expect(within(bar).getByText('Account, always last')).toBeInTheDocument()
    expect(chosenTabs()).toEqual(['Shows', 'Library', 'Browse'])
    // Home and Account are not controls: nothing changes, moves or removes them.
    expect(within(bar).queryByRole('button', { name: /Home|Account/ })).toBeNull()
  })

  it('shows the tabs the account stores', () => {
    renderEditor(<BottomBarCard />, { version: 1, bottom_bar: ['atlas', 'browse', 'radio'] })
    expect(chosenTabs()).toEqual(['Atlas', 'Browse', 'Radio'])
  })

  it('disables the arrows at the ends of the bar rather than removing them', () => {
    renderEditor(<BottomBarCard />, null)

    expect(button('Move Shows left')).toBeDisabled()
    expect(button('Move Shows right')).toBeEnabled()
    expect(button('Move Library left')).toBeEnabled()
    expect(button('Move Browse right')).toBeDisabled()
  })

  it('moves a tab, saves the new order, and says where the tab went', async () => {
    const user = userEvent.setup()
    renderEditor(<BottomBarCard />, null)

    await user.click(button('Move Shows right'))

    await waitFor(() => expect(chosenTabs()).toEqual(['Library', 'Shows', 'Browse']))
    expect(savedRequests(apiRequest)).toEqual([
      { method: 'PUT', document: { version: 1, bottom_bar: ['library', 'shows', 'browse'] } },
    ])
    expect(screen.getByText('Shows moved right, now 2 of 3.')).toBeInTheDocument()
    // The same arrow of the same tab, so a second press moves it again.
    expect(button('Move Shows right')).toHaveFocus()
    expect(await screen.findByText('Saved')).toBeInTheDocument()
  })

  it('gives focus to the other arrow when a tab reaches the end of the bar', async () => {
    const user = userEvent.setup()
    renderEditor(<BottomBarCard />, null)

    await user.click(button('Move Library right'))

    await waitFor(() => expect(chosenTabs()).toEqual(['Shows', 'Browse', 'Library']))
    expect(button('Move Library right')).toBeDisabled()
    expect(button('Move Library left')).toHaveFocus()
  })

  it('changes a tab to a page that is not on the bar', async () => {
    const user = userEvent.setup()
    renderEditor(<BottomBarCard />, null)

    const list = await openListFor(user, 'Library')
    await user.click(row(list, 'Atlas'))

    await waitFor(() => expect(chosenTabs()).toEqual(['Shows', 'Atlas', 'Browse']))
    expect(savedRequests(apiRequest)).toEqual([
      { method: 'PUT', document: { version: 1, bottom_bar: ['shows', 'atlas', 'browse'] } },
    ])
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    // Focus comes back to the tab that changed, under its new name.
    await waitFor(() => expect(button('Change Atlas')).toHaveFocus())
    expect(await screen.findByText('Saved')).toBeInTheDocument()
  })

  it('swaps the two tabs when the page picked is already on the bar', async () => {
    const user = userEvent.setup()
    renderEditor(<BottomBarCard />, null)

    const list = await openListFor(user, 'Shows')
    expect(within(list).getByText('Picking one that is already on your bar swaps the two.')).toBeInTheDocument()
    await user.click(row(list, 'Browse'))

    await waitFor(() => expect(chosenTabs()).toEqual(['Browse', 'Library', 'Shows']))
    expect(savedRequests(apiRequest)).toEqual([
      { method: 'PUT', document: { version: 1, bottom_bar: ['browse', 'library', 'shows'] } },
    ])
  })

  it('marks the tab being changed and tags the pages already on the bar', async () => {
    const user = userEvent.setup()
    renderEditor(<BottomBarCard />, null)

    const list = await openListFor(user, 'Library')

    expect(row(list, 'Library')).toHaveAttribute('aria-current', 'true')
    expect(row(list, 'Library')).not.toHaveTextContent('On your bar')
    expect(row(list, 'Shows')).toHaveTextContent('On your bar')
    expect(row(list, 'Shows')).not.toHaveAttribute('aria-current')
    expect(row(list, 'Atlas')).not.toHaveTextContent('On your bar')
    // Browse leads the list, named for what it holds.
    expect(row(list, 'Browse')).toHaveTextContent('All pages')
    expect(row(list, 'Browse')).toHaveTextContent('On your bar')
    // A row is spoken as its parts, apart: read from its content they run
    // together ("ShowsOn your bar").
    expect(row(list, 'Library')).toHaveAccessibleName('Library')
    expect(row(list, 'Shows')).toHaveAccessibleName('Shows, On your bar')
    expect(row(list, 'Browse')).toHaveAccessibleName('Browse, All pages, On your bar')
    // Home leads every bar already, so it is not a choice.
    expect(within(list).queryByRole('button', { name: /^Home\b/ })).toBeNull()
  })

  it('saves nothing when the page picked is the one the tab already shows', async () => {
    const user = userEvent.setup()
    renderEditor(<BottomBarCard />, null)

    const list = await openListFor(user, 'Shows')
    await user.click(row(list, 'Shows'))

    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    expect(apiRequest).not.toHaveBeenCalled()
    expect(chosenTabs()).toEqual(['Shows', 'Library', 'Browse'])
  })

  it('says where Browse stays, only in the list for the Browse tab', async () => {
    const user = userEvent.setup()
    renderEditor(<BottomBarCard />, null)
    const line = 'Browse stays one tap away in your Account tab.'

    const forBrowse = await openListFor(user, 'Browse')
    expect(within(forBrowse).getByText(line)).toBeInTheDocument()
    await user.keyboard('{Escape}')
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())

    const forShows = await openListFor(user, 'Shows')
    expect(within(forShows).queryByText(line)).toBeNull()
  })

  it('keeps the top bar list the account stores in what it saves', async () => {
    const user = userEvent.setup()
    renderEditor(<BottomBarCard />, { version: 1, top_bar: TOP_LIST })

    await user.click(button('Move Shows right'))

    await waitFor(() => expect(savedRequests(apiRequest)).toHaveLength(1))
    expect(savedRequests(apiRequest)[0]).toEqual({
      method: 'PUT',
      document: { version: 1, bottom_bar: ['library', 'shows', 'browse'], top_bar: TOP_LIST },
    })
  })

  it('saves with the top bar list the account holds now, not the one this tab last read', async () => {
    const user = userEvent.setup()
    const { client } = renderEditor(<BottomBarCard />, { version: 1, top_bar: TOP_LIST })
    const fromAnotherDevice = ['radio', 'atlas', 'venues']
    savedOnAnotherDevice({ version: 1, top_bar: fromAnotherDevice })

    await user.click(button('Move Shows right'))

    const saved = { version: 1, bottom_bar: ['library', 'shows', 'browse'], top_bar: fromAnotherDevice }
    await waitFor(() => expect(savedRequests(apiRequest)).toEqual([{ method: 'PUT', document: saved }]))
    // The tab has the other device's list from then on.
    await waitFor(() => expect(cachedShortcuts(client)).toEqual(saved))
  })

  describe('Reset to default', () => {
    it('is disabled while the account stores no bottom bar list', () => {
      renderEditor(<BottomBarCard />, { version: 1, top_bar: TOP_LIST })
      expect(button('Reset to default')).toBeDisabled()
    })

    it('drops the bottom bar list and keeps the top bar list', async () => {
      const user = userEvent.setup()
      const stored: NavShortcutsDocument = {
        version: 1,
        bottom_bar: ['atlas', 'browse', 'radio'],
        top_bar: TOP_LIST,
      }
      renderEditor(<BottomBarCard />, stored)

      await user.click(button('Reset to default'))

      await waitFor(() => expect(chosenTabs()).toEqual(['Shows', 'Library', 'Browse']))
      expect(savedRequests(apiRequest)).toEqual([
        { method: 'PUT', document: { version: 1, top_bar: TOP_LIST } },
      ])
      // Reset has nothing left to reset, so focus moves on to the bar.
      await waitFor(() => expect(button('Reset to default')).toBeDisabled())
      expect(button('Change Shows')).toHaveFocus()
    })

    it('deletes the stored document when the bottom bar list was all it held', async () => {
      const user = userEvent.setup()
      const { client } = renderEditor(<BottomBarCard />, {
        version: 1,
        bottom_bar: ['atlas', 'browse', 'radio'],
      })

      await user.click(button('Reset to default'))

      await waitFor(() => expect(chosenTabs()).toEqual(['Shows', 'Library', 'Browse']))
      expect(savedRequests(apiRequest)).toEqual([{ method: 'DELETE', document: undefined }])
      expect(cachedShortcuts(client)).toBeNull()
    })
  })

  it('puts the bar back and says so when a save fails', async () => {
    const user = userEvent.setup()
    renderEditor(<BottomBarCard />, null)
    refuseNextSave()

    await user.click(button('Move Shows right'))

    expect(await screen.findByRole('alert')).toHaveTextContent(FAILURE)
    expect(chosenTabs()).toEqual(['Shows', 'Library', 'Browse'])
    expect(screen.queryByText('Saved')).toBeNull()

    // The next save that works clears the failure.
    await user.click(button('Move Shows right'))
    expect(await screen.findByText('Saved')).toBeInTheDocument()
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it('puts the bar back when the account cannot be read before a save', async () => {
    const user = userEvent.setup()
    renderEditor(<BottomBarCard />, null)
    apiRequest.mockRejectedValueOnce(new Error('offline'))

    await user.click(button('Move Shows right'))

    expect(await screen.findByRole('alert')).toHaveTextContent(FAILURE)
    expect(chosenTabs()).toEqual(['Shows', 'Library', 'Browse'])
    expect(savedRequests(apiRequest)).toEqual([])
  })

  it('says a move again when the same move follows a failed save', async () => {
    const user = userEvent.setup()
    renderEditor(<BottomBarCard />, null)
    refuseNextSave()
    const said = screen.getAllByRole('status')[1]

    await user.click(button('Move Shows right'))
    expect(await screen.findByRole('alert')).toHaveTextContent(FAILURE)
    // A region speaks only when its text changes, so the move put back is unsaid.
    expect(said).toBeEmptyDOMElement()

    await user.click(button('Move Shows right'))
    expect(said).toHaveTextContent('Shows moved right, now 2 of 3.')
  })

  it('stops saying a move once a later change has nothing to say', async () => {
    const user = userEvent.setup()
    renderEditor(<BottomBarCard />, null)
    const said = screen.getAllByRole('status')[1]

    await user.click(button('Move Shows right'))
    expect(said).toHaveTextContent('Shows moved right, now 2 of 3.')
    await waitFor(() => expect(button('Reset to default')).toBeEnabled())

    await user.click(button('Reset to default'))
    expect(said).toBeEmptyDOMElement()
  })

  it('saves nothing when a page is picked for a bar that a failed save has since put back', async () => {
    const user = userEvent.setup()
    const { client } = renderEditor(<BottomBarCard />, null)
    let refuse!: () => void
    const heldSave = new Promise((_resolve, reject) => {
      refuse = () => reject(new Error('refused'))
    })
    apiRequest.mockImplementation((endpoint: string, options: { method: string; body?: string }) =>
      options.method === 'GET' ? answerAsServer(endpoint, options) : heldSave
    )

    // The move shows at once, so the list opens on Library, Shows, Browse.
    await user.click(button('Move Shows right'))
    const list = await openListFor(user, 'Library')
    await waitFor(() => expect(savedRequests(apiRequest)).toHaveLength(1))
    await act(async () => refuse())
    // The bar is Shows, Library, Browse again: the first tab is Shows now.
    await waitFor(() => expect(cachedShortcuts(client)).toBeNull())

    await user.click(row(list, 'Atlas'))

    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    expect(chosenTabs()).toEqual(['Shows', 'Library', 'Browse'])
    expect(savedRequests(apiRequest)).toHaveLength(1)
  })

  it('changes nothing until the profile has been read', () => {
    renderEditor(<BottomBarCard />, undefined)

    for (const control of screen.getAllByRole('button')) expect(control).toBeDisabled()
  })

  it('changes nothing while the account stores a document of another version', () => {
    renderEditor(<BottomBarCard />, { version: 2, bottom_bar: ['atlas', 'browse', 'radio'] })

    expect(chosenTabs()).toEqual(['Shows', 'Library', 'Browse'])
    for (const control of screen.getAllByRole('button')) expect(control).toBeDisabled()
  })

  // A list naming a page this build does not know is not shown: the bar is
  // the default. What is edited is what is shown.
  it('replaces a stored list it cannot show with the changed default, and offers Reset for it', async () => {
    const user = userEvent.setup()
    renderEditor(<BottomBarCard />, {
      version: 1,
      bottom_bar: ['atlas', 'a_page_from_later', 'browse'],
      top_bar: TOP_LIST,
    })
    expect(chosenTabs()).toEqual(['Shows', 'Library', 'Browse'])
    expect(button('Reset to default')).toBeEnabled()

    await user.click(button('Move Shows right'))

    await waitFor(() => expect(chosenTabs()).toEqual(['Library', 'Shows', 'Browse']))
    expect(savedRequests(apiRequest)).toEqual([
      {
        method: 'PUT',
        document: { version: 1, bottom_bar: ['library', 'shows', 'browse'], top_bar: TOP_LIST },
      },
    ])
  })

  it('gives focus back to the tab when its list is closed without a choice', async () => {
    const user = userEvent.setup()
    renderEditor(<BottomBarCard />, null)

    await openListFor(user, 'Library')
    await user.keyboard('{Escape}')

    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    await waitFor(() => expect(button('Change Library')).toHaveFocus())
    expect(apiRequest).not.toHaveBeenCalled()
  })

  it('gives focus back to the tab when the page picked is the one it already shows', async () => {
    const user = userEvent.setup()
    renderEditor(<BottomBarCard />, null)

    await user.click(row(await openListFor(user, 'Library'), 'Library'))

    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    await waitFor(() => expect(button('Change Library')).toHaveFocus())
  })

  // After the first click the arrow under the pointer belongs to the tab that
  // took this one's place: a second click there would move that one back.
  it('moves a tab once for a double-click on its arrow', async () => {
    const user = userEvent.setup()
    renderEditor(<BottomBarCard />, null)

    await user.dblClick(button('Move Shows right'))

    await waitFor(() => expect(chosenTabs()).toEqual(['Library', 'Shows', 'Browse']))
    await waitFor(() => expect(screen.getByText('Saved')).toBeInTheDocument())
    expect(savedRequests(apiRequest)).toHaveLength(1)
  })

  it('says Saved in a status region that was on the page before the save', async () => {
    const user = userEvent.setup()
    renderEditor(<BottomBarCard />, null)
    const regions = screen.getAllByRole('status')
    expect(regions.map(region => region.textContent)).toEqual(['', ''])

    await user.click(button('Move Shows right'))

    await waitFor(() => expect(regions[0]).toHaveTextContent('Saved'))
    expect(regions[1]).toHaveTextContent('Shows moved right, now 2 of 3.')
    expect(screen.getAllByRole('status')).toEqual(regions)
  })
})
