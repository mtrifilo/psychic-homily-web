import { Activity } from 'react'
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { act, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, defaultScheduler, notifyManager } from '@tanstack/react-query'
import { renderWithProviders } from '@/test/utils'
import { queryKeys } from '@/lib/queryClient'
import { installMatchMedia } from '@/test/mocks/matchMedia'
import { resolveNameplatePreferences } from '@/features/home/nameplatePreferences'

const apiRequest = vi.fn()
vi.mock('@/lib/api', async importOriginal => ({
  ...(await importOriginal<object>()),
  apiRequest: (...args: unknown[]) => apiRequest(...args),
}))

import { HomePageMotionCard } from './HomePageMotionCard'

const REDUCED_MOTION_QUERY = '(prefers-reduced-motion: reduce)'
const REDUCED_MOTION_LINE =
  'Your system is set to reduce motion, so the nameplate stays still on this device.'
const SAVE_FAILED = 'Failed to save to your account'

/** The profile payload as the backend sends it: an account that never
 *  stored a preference has no `preferences` object at all. */
function profile(preferences?: Record<string, unknown>, id = 7) {
  return { success: true, user: { id, ...(preferences ? { preferences } : {}) } }
}

/** Kept with no observer: the shared test client's `gcTime: 0` would drop
 *  the entry an optimistic write lands in. */
function client(payload?: unknown) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  if (payload !== undefined) queryClient.setQueryData(queryKeys.auth.profile, payload)
  return queryClient
}

/** Every PATCH answers when the test says; every other request waits. */
function holdSaves() {
  const saves: { body: Record<string, boolean>; resolve: () => void; reject: () => void }[] = []
  apiRequest.mockImplementation((_endpoint: string, options?: { method?: string; body?: string }) =>
    options?.method === 'PATCH'
      ? new Promise((resolve, reject) => {
          const body = JSON.parse(options.body ?? '{}')
          saves.push({
            body,
            resolve: () =>
              resolve({ success: true, nameplate_motion: true, nameplate_pause_button: true, ...body }),
            reject: () => reject(new Error('Service unavailable')),
          })
        })
      : new Promise(() => {})
  )
  return saves
}

const motionSwitch = () => screen.getByRole('switch', { name: 'Animate the nameplate' })
const buttonSwitch = () => screen.getByRole('switch', { name: 'Show the pause button' })
const stored = (queryClient: QueryClient) =>
  resolveNameplatePreferences(queryClient.getQueryData(queryKeys.auth.profile))

describe('HomePageMotionCard', () => {
  let matchMedia: ReturnType<typeof installMatchMedia>

  beforeEach(() => {
    matchMedia = installMatchMedia({ [REDUCED_MOTION_QUERY]: false })
    apiRequest.mockReset()
    // Each save's notifications run in the same task, so the assertions
    // below see what the card renders once a save has settled.
    notifyManager.setScheduler(callback => callback())
  })

  afterEach(() => {
    matchMedia.restore()
    notifyManager.setScheduler(defaultScheduler)
  })

  it('names the card and each switch, with its help line as its description', () => {
    holdSaves()
    renderWithProviders(<HomePageMotionCard />, { queryClient: client(profile()) })

    expect(screen.getByText('Home page motion')).toBeInTheDocument()
    expect(
      screen.getByText('Your choices are saved to your account and follow you across devices.')
    ).toBeInTheDocument()
    expect(motionSwitch()).toHaveAccessibleDescription(
      'The lights breathe. On larger screens they also take a strike every few seconds.'
    )
    expect(buttonSwitch()).toHaveAccessibleDescription(
      'Keep a pause button beside the nameplate on larger screens. A phone has no button: pause with the switch above.'
    )
  })

  it.each([
    ['no preferences row', profile()],
    ['preferences stored as null', profile({ nameplate_motion: null, nameplate_pause_button: null })],
  ])('shows both switches on for an account with %s', (_case, payload) => {
    holdSaves()
    renderWithProviders(<HomePageMotionCard />, { queryClient: client(payload) })
    expect(motionSwitch()).toBeChecked()
    expect(buttonSwitch()).toBeChecked()
  })

  it('shows what the account stores', () => {
    holdSaves()
    renderWithProviders(<HomePageMotionCard />, {
      queryClient: client(profile({ nameplate_motion: false, nameplate_pause_button: false })),
    })
    expect(motionSwitch()).not.toBeChecked()
    expect(buttonSwitch()).not.toBeChecked()
  })

  it('keeps the switches disabled until the profile names the viewer', () => {
    holdSaves()
    renderWithProviders(<HomePageMotionCard />, { queryClient: client() })
    expect(motionSwitch()).toBeDisabled()
    expect(buttonSwitch()).toBeDisabled()
  })

  it('says nothing about reduced motion, and keeps no space for it, without it', () => {
    holdSaves()
    renderWithProviders(<HomePageMotionCard />, { queryClient: client(profile()) })
    expect(screen.queryByText(REDUCED_MOTION_LINE)).not.toBeInTheDocument()
    // The two switch rows are all the card's content holds.
    expect(buttonSwitch().closest('[data-slot="card-content"]')?.children).toHaveLength(2)
  })

  it('says the nameplate stays still under reduced motion, under the switches, which stay usable', () => {
    holdSaves()
    matchMedia.set(REDUCED_MOTION_QUERY, true)
    renderWithProviders(<HomePageMotionCard />, { queryClient: client(profile()) })
    const line = screen.getByText(REDUCED_MOTION_LINE)
    expect(buttonSwitch().compareDocumentPosition(line) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(motionSwitch()).toBeEnabled()
    expect(buttonSwitch()).toBeEnabled()
  })

  it('saves each switch to the account and says Saved once the account took it', async () => {
    const user = userEvent.setup()
    const saves = holdSaves()
    const queryClient = client(profile())
    renderWithProviders(<HomePageMotionCard />, { queryClient })

    await user.click(motionSwitch())
    expect(motionSwitch()).not.toBeChecked()
    expect(saves[0].body).toEqual({ nameplate_motion: false })
    expect(screen.queryByRole('status')).not.toBeInTheDocument()
    await act(async () => saves[0].resolve())
    expect(screen.getByRole('status')).toHaveTextContent('Saved')
    expect(stored(queryClient).motion).toBe(false)

    await user.click(buttonSwitch())
    expect(buttonSwitch()).not.toBeChecked()
    expect(saves[1].body).toEqual({ nameplate_pause_button: false })
    // A new change takes the last confirmation down.
    expect(screen.queryByRole('status')).not.toBeInTheDocument()
    await act(async () => saves[1].resolve())
    expect(screen.getByRole('status')).toHaveTextContent('Saved')
    expect(stored(queryClient).pauseButton).toBe(false)
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })

  it('takes Saved down after 3 seconds', async () => {
    vi.useFakeTimers()
    try {
      const saves = holdSaves()
      renderWithProviders(<HomePageMotionCard />, { queryClient: client(profile()) })
      await act(async () => motionSwitch().click())
      await act(async () => saves[0].resolve())
      expect(screen.getByRole('status')).toHaveTextContent('Saved')
      act(() => vi.advanceTimersByTime(3000))
      expect(screen.queryByRole('status')).not.toBeInTheDocument()
    } finally {
      vi.useRealTimers()
    }
  })

  it('keeps the switches enabled while a save is in flight', async () => {
    const user = userEvent.setup()
    holdSaves()
    renderWithProviders(<HomePageMotionCard />, { queryClient: client(profile()) })
    await user.click(motionSwitch())
    expect(motionSwitch()).toBeEnabled()
    expect(buttonSwitch()).toBeEnabled()
  })

  it('keeps each choice whose save failed, and shows one error box, below everything else', async () => {
    const user = userEvent.setup()
    const saves = holdSaves()
    matchMedia.set(REDUCED_MOTION_QUERY, true)
    const queryClient = client(profile())
    renderWithProviders(<HomePageMotionCard />, { queryClient })

    await user.click(motionSwitch())
    await act(async () => saves[0].reject())
    expect(motionSwitch()).not.toBeChecked()
    expect(screen.getByRole('alert')).toHaveTextContent(SAVE_FAILED)
    // The account still holds what it held.
    expect(stored(queryClient).motion).toBe(true)

    await user.click(buttonSwitch())
    await act(async () => saves[1].reject())
    expect(buttonSwitch()).not.toBeChecked()
    expect(screen.getAllByRole('alert')).toHaveLength(1)
    expect(screen.getByRole('alert')).toHaveTextContent(SAVE_FAILED)
    expect(screen.queryByRole('status')).not.toBeInTheDocument()
    // The feedback is the card's last line.
    const line = screen.getByText(REDUCED_MOTION_LINE)
    expect(line.compareDocumentPosition(screen.getByRole('alert')) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(screen.getByRole('alert').nextElementSibling).toBeNull()
  })

  it('takes the error box down when the switch whose save failed is changed again', async () => {
    const user = userEvent.setup()
    const saves = holdSaves()
    renderWithProviders(<HomePageMotionCard />, { queryClient: client(profile()) })

    await user.click(buttonSwitch())
    await act(async () => saves[0].reject())
    expect(screen.getByRole('alert')).toHaveTextContent(SAVE_FAILED)

    await user.click(buttonSwitch())
    expect(buttonSwitch()).toBeChecked()
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    await act(async () => saves[1].resolve())
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    expect(screen.getByRole('status')).toHaveTextContent('Saved')
  })

  it('never shows Saved beside a failure that still stands', async () => {
    const user = userEvent.setup()
    const saves = holdSaves()
    renderWithProviders(<HomePageMotionCard />, { queryClient: client(profile()) })

    await user.click(motionSwitch())
    await act(async () => saves[0].reject())
    await user.click(buttonSwitch())
    await act(async () => saves[1].resolve())
    expect(screen.getByRole('alert')).toHaveTextContent(SAVE_FAILED)
    expect(screen.queryByRole('status')).not.toBeInTheDocument()
  })

  it('shows another account signed in to the same tab neither the kept choice nor the box', async () => {
    const user = userEvent.setup()
    const saves = holdSaves()
    const queryClient = client(profile())
    const first = renderWithProviders(<HomePageMotionCard />, { queryClient })
    await user.click(motionSwitch())
    await act(async () => saves[0].reject())
    expect(screen.getByRole('alert')).toBeInTheDocument()
    first.unmount()

    // Sign-in replaces the profile; it does not clear the mutation cache.
    queryClient.setQueryData(queryKeys.auth.profile, profile(undefined, 8))
    renderWithProviders(<HomePageMotionCard />, { queryClient })
    expect(motionSwitch()).toBeChecked()
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })

  // Next keeps a page the person left mounted in a hidden Activity: its
  // effects are torn down and no per-call callback fires for a save that
  // settles meanwhile. The card element is the same one throughout, so
  // showing it again re-renders nothing by itself.
  describe('when a navigation hides the page and shows it again', () => {
    function renderLeavable(queryClient: QueryClient) {
      const card = <HomePageMotionCard />
      const routed = (mode: 'visible' | 'hidden') => <Activity mode={mode}>{card}</Activity>
      const view = renderWithProviders(routed('visible'), { queryClient })
      return {
        leave: () => view.rerender(routed('hidden')),
        comeBack: () => view.rerender(routed('visible')),
      }
    }

    it('keeps the choice and the box when the save fails while it is hidden', async () => {
      const user = userEvent.setup()
      const saves = holdSaves()
      const queryClient = client(profile())
      const page = renderLeavable(queryClient)
      await user.click(buttonSwitch())
      page.leave()
      await act(async () => saves[0].reject())
      page.comeBack()
      expect(buttonSwitch()).not.toBeChecked()
      expect(screen.getByRole('alert')).toHaveTextContent(SAVE_FAILED)
      expect(stored(queryClient).pauseButton).toBe(true)
    })

    it('follows the account when the save succeeds while it is hidden', async () => {
      const user = userEvent.setup()
      const saves = holdSaves()
      const queryClient = client(profile())
      const page = renderLeavable(queryClient)
      await user.click(motionSwitch())
      page.leave()
      await act(async () => saves[0].resolve())
      page.comeBack()
      expect(motionSwitch()).not.toBeChecked()
      expect(screen.queryByRole('alert')).not.toBeInTheDocument()

      // Turned back on elsewhere, and the profile has caught up.
      act(() => {
        queryClient.setQueryData(queryKeys.auth.profile, profile({ nameplate_motion: true }))
      })
      expect(motionSwitch()).toBeChecked()
    })
  })

  it('works from the keyboard: Tab reaches each switch and Space toggles it', async () => {
    const user = userEvent.setup()
    const saves = holdSaves()
    renderWithProviders(<HomePageMotionCard />, { queryClient: client(profile()) })

    await user.tab()
    expect(motionSwitch()).toHaveFocus()
    await user.keyboard(' ')
    expect(motionSwitch()).not.toBeChecked()
    expect(saves[0].body).toEqual({ nameplate_motion: false })

    await user.tab()
    expect(buttonSwitch()).toHaveFocus()
    await user.keyboard(' ')
    expect(buttonSwitch()).not.toBeChecked()
    expect(saves[1].body).toEqual({ nameplate_pause_button: false })
  })
})
