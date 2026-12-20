import { Activity } from 'react'
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { act, fireEvent, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, defaultScheduler, notifyManager } from '@tanstack/react-query'
import { renderWithProviders } from '@/test/utils'
import { queryKeys } from '@/lib/queryClient'
import { installMatchMedia } from '@/test/mocks/matchMedia'
import { resolveNameplatePreferences } from '../nameplatePreferences'

vi.mock('./HomeDateline', () => ({
  HomeDateline: ({ form, className }: { form: string; className?: string }) => (
    <p data-testid={`dateline-${form}`} className={className} />
  ),
}))
vi.mock('./scrying-grid/ScryingGridWordmark', () => ({
  ScryingGridWordmark: (props: Record<string, unknown>) => (
    <div
      data-testid="wordmark"
      data-preset={String(props.preset)}
      data-motion={String(props.motion)}
      data-heading={String(props.heading)}
      data-lines={JSON.stringify(props.lines)}
      data-paused={String(props.paused)}
      data-held={String(props.rigHeld)}
      data-tuning={JSON.stringify(props.rigTuning)}
      className={String(props.className)}
    />
  ),
}))

const apiRequest = vi.fn()
vi.mock('@/lib/api', async importOriginal => ({
  ...(await importOriginal<object>()),
  apiRequest: (...args: unknown[]) => apiRequest(...args),
}))

import { HomeNameplate } from './HomeNameplate'
import { useSaveNameplatePreference } from '../hooks/useNameplatePreferences'

const REDUCED_MOTION_QUERY = '(prefers-reduced-motion: reduce)'

/** The profile payload as the backend sends it: an account that never
 *  stored a preference has no `preferences` object at all. */
function profile(preferences?: Record<string, unknown>, id = 7) {
  return { success: true, user: { id, ...(preferences ? { preferences } : {}) } }
}

/** A PATCH that answers when the test says; every other request waits. */
function holdSaves() {
  const saves: { resolve: () => void; reject: (error?: unknown) => void }[] = []
  apiRequest.mockImplementation((_endpoint: string, options?: { method?: string; body?: string }) =>
    options?.method === 'PATCH'
      ? new Promise((resolve, reject) => {
          const body = JSON.parse(options.body ?? '{}')
          saves.push({
            resolve: () => resolve({ success: true, nameplate_pause_button: true, ...body }),
            reject: (error = new Error('Service unavailable')) => reject(error),
          })
        })
      : new Promise(() => {})
  )
  return saves
}

const motionInCache = (queryClient: QueryClient) =>
  resolveNameplatePreferences(queryClient.getQueryData(queryKeys.auth.profile)).motion

/** Kept with no observer: the shared test client's `gcTime: 0` would drop
 *  the entry an optimistic write lands in. */
function client(payload?: unknown) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  if (payload !== undefined) queryClient.setQueryData(queryKeys.auth.profile, payload)
  return queryClient
}

function renderNameplate(queryClient: QueryClient) {
  return renderWithProviders(<HomeNameplate />, { queryClient })
}

const wordmark = () => screen.getByTestId('wordmark')
const hairline = () => screen.getByTestId('dateline-long').nextElementSibling as HTMLElement

describe('HomeNameplate', () => {
  let matchMedia: ReturnType<typeof installMatchMedia>
  let profileRead: { resolve: (value: unknown) => void }

  beforeEach(() => {
    matchMedia = installMatchMedia({ [REDUCED_MOTION_QUERY]: false })
    apiRequest.mockReset()
    // The profile read waits until a test answers it; the nameplate PATCH
    // echoes what it stored.
    apiRequest.mockImplementation((endpoint: string, options?: { method?: string; body?: string }) => {
      if (options?.method === 'PATCH') {
        return Promise.resolve({
          success: true,
          nameplate_pause_button: true,
          ...JSON.parse(options.body ?? '{}'),
        })
      }
      return new Promise(resolve => {
        profileRead = { resolve }
      })
    })
  })

  afterEach(() => {
    matchMedia.restore()
    notifyManager.setScheduler(defaultScheduler)
  })

  // jsdom applies no stylesheet: the breakpoint classes are the contract.
  it('is the short dateline alone below sm, where the bar carries the wordmark', () => {
    renderNameplate(client(profile()))

    expect(screen.getByTestId('dateline-short')).toHaveClass('sm:hidden')
    // Narrower than the board, the line may wrap; its height is reserved.
    expect(screen.getByTestId('dateline-short')).toHaveClass('max-[429px]:min-h-11')
    expect(wordmark().parentElement).toHaveClass('hidden', 'sm:block')
  })

  it('sets the one-line nameplate from sm as the rig, scaled to the column, no second h1, the long dateline and the hairline beneath', () => {
    renderNameplate(client(profile()))

    expect(wordmark()).toHaveAttribute('data-preset', 'nameplate')
    expect(wordmark()).toHaveAttribute('data-motion', 'rig')
    expect(wordmark()).toHaveAttribute('data-heading', 'false')
    expect(wordmark()).toHaveAttribute('data-lines', '["PSYCHIC HOMILY"]')
    // 56px at a 640 viewport, 100px from 1429 (the board's 1440 included).
    expect(wordmark()).toHaveClass('h-[clamp(56px,7vw,100px)]', 'max-w-full')
    // Bolts start at the top bar's bottom edge: the gap above the box.
    expect(wordmark().parentElement).toHaveStyle({ paddingTop: '32px' })
    expect(wordmark()).toHaveAttribute('data-tuning', JSON.stringify({ strikeOriginAbove: 32 }))
    expect(wordmark().parentElement).toContainElement(screen.getByTestId('dateline-long'))
    // The long line may wrap just above sm; its second row is reserved.
    expect(screen.getByTestId('dateline-long')).toHaveClass('max-[669px]:min-h-9')
    expect(hairline()).toHaveClass('mt-4')
    expect(hairline().firstElementChild).toHaveClass('h-px', 'w-full', 'bg-border')
  })

  describe('before the profile has answered', () => {
    it('holds the still frame and shows no button, then follows the answer', async () => {
      renderNameplate(client())
      expect(wordmark()).toHaveAttribute('data-held', 'true')
      expect(wordmark()).toHaveAttribute('data-paused', 'true')
      expect(screen.queryByRole('button')).not.toBeInTheDocument()

      await act(async () => profileRead.resolve(profile({ nameplate_motion: false })))
      expect(await screen.findByRole('button', { name: 'Play animation' })).toBeInTheDocument()
      expect(wordmark()).toHaveAttribute('data-held', 'false')
      expect(wordmark()).toHaveAttribute('data-paused', 'true')
    })
  })

  it('runs the rig with the button for an account with no preferences object', () => {
    renderNameplate(client(profile()))
    expect(wordmark()).toHaveAttribute('data-held', 'false')
    expect(wordmark()).toHaveAttribute('data-paused', 'false')
    const button = screen.getByRole('button', { name: 'Pause animation' })
    expect(button).not.toHaveAttribute('aria-pressed')
  })

  it('starts paused for an account that paused it, with the play button', () => {
    renderNameplate(client(profile({ nameplate_motion: false })))
    expect(wordmark()).toHaveAttribute('data-paused', 'true')
    expect(screen.getByRole('button', { name: 'Play animation' })).not.toHaveAttribute('aria-pressed')
  })

  it('draws no button when the account hid it, and the hairline is the same either way', () => {
    const shown = renderNameplate(client(profile()))
    const withButton = hairline().className
    // On the hairline, out of flow: it adds no height.
    expect(screen.getByRole('button').parentElement).toHaveClass('absolute')
    shown.unmount()

    renderNameplate(client(profile({ nameplate_pause_button: false })))
    expect(screen.queryByRole('button')).not.toBeInTheDocument()
    expect(hairline().className).toBe(withButton)
    expect(hairline().children).toHaveLength(1)
    // Hiding the button does not pause the motion.
    expect(wordmark()).toHaveAttribute('data-paused', 'false')
  })

  it('draws no button under reduced motion, and hides it by CSS before the hook knows', () => {
    const before = renderNameplate(client(profile()))
    expect(screen.getByRole('button').parentElement).toHaveClass('motion-reduce:hidden')
    before.unmount()

    matchMedia.set(REDUCED_MOTION_QUERY, true)
    renderNameplate(client(profile()))
    expect(screen.queryByRole('button')).not.toBeInTheDocument()
  })

  it('pauses and plays from the keyboard, saving each choice to the account', async () => {
    const user = userEvent.setup()
    const queryClient = client(profile())
    renderNameplate(queryClient)

    await user.tab()
    expect(screen.getByRole('button', { name: 'Pause animation' })).toHaveFocus()
    await user.keyboard('{Enter}')
    expect(wordmark()).toHaveAttribute('data-paused', 'true')
    expect(screen.getByRole('button', { name: 'Play animation' })).toHaveFocus()
    expect(apiRequest).toHaveBeenLastCalledWith(
      expect.stringMatching(/\/auth\/preferences\/nameplate$/),
      { method: 'PATCH', body: JSON.stringify({ nameplate_motion: false }) }
    )
    expect(
      resolveNameplatePreferences(queryClient.getQueryData(queryKeys.auth.profile)).motion
    ).toBe(false)

    await user.keyboard(' ')
    expect(wordmark()).toHaveAttribute('data-paused', 'false')
    expect(screen.getByRole('button', { name: 'Pause animation' })).toBeInTheDocument()
    expect(apiRequest).toHaveBeenLastCalledWith(
      expect.stringMatching(/\/auth\/preferences\/nameplate$/),
      { method: 'PATCH', body: JSON.stringify({ nameplate_motion: true }) }
    )
  })

  it('keeps a pause the account did not take, and says so under the button', async () => {
    const user = userEvent.setup()
    apiRequest.mockImplementation(() => Promise.reject(new Error('Service unavailable')))
    const queryClient = client(profile())
    renderNameplate(queryClient)

    await user.click(screen.getByRole('button', { name: 'Pause animation' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Failed to save to your account')
    // The motion stays stopped for this page view...
    expect(wordmark()).toHaveAttribute('data-paused', 'true')
    expect(screen.getByRole('button', { name: 'Play animation' })).toBeInTheDocument()
    // ...while the cache holds what the account still stores.
    expect(
      resolveNameplatePreferences(queryClient.getQueryData(queryKeys.auth.profile)).motion
    ).toBe(true)
  })

  it('keeps the pause when the save fails after the home was left and opened again', async () => {
    // Query notifications run in the same task, so the assertions below see
    // what the component renders once the rollback has reached it.
    notifyManager.setScheduler(callback => callback())
    const user = userEvent.setup()
    const saves = holdSaves()
    const queryClient = client(profile())
    const first = renderNameplate(queryClient)
    await user.click(screen.getByRole('button', { name: 'Pause animation' }))
    first.unmount()

    renderNameplate(queryClient)
    await act(async () => saves[0].reject())
    // The cache is back at the stored value, which is on...
    expect(motionInCache(queryClient)).toBe(true)
    // ...and the motion the person paused stays paused.
    expect(wordmark()).toHaveAttribute('data-paused', 'true')
    expect(screen.getByRole('button', { name: 'Play animation' })).toBeInTheDocument()
  })

  it('does not carry a failed press over to another account signing in on the same tab', async () => {
    notifyManager.setScheduler(callback => callback())
    const user = userEvent.setup()
    const saves = holdSaves()
    const queryClient = client(profile())
    const first = renderNameplate(queryClient)
    await user.click(screen.getByRole('button', { name: 'Pause animation' }))
    // The first viewer's session had ended: the save answers 401.
    await act(async () => saves[0].reject(Object.assign(new Error('Unauthorized'), { status: 401 })))
    first.unmount()

    // Sign-in replaces the profile; it does not clear the mutation cache.
    queryClient.setQueryData(queryKeys.auth.profile, profile(undefined, 8))
    renderNameplate(queryClient)
    expect(wordmark()).toHaveAttribute('data-paused', 'false')
    expect(screen.getByRole('button', { name: 'Pause animation' })).toBeInTheDocument()
  })

  it('drops this visit\'s press when another account takes over the profile', async () => {
    notifyManager.setScheduler(callback => callback())
    const user = userEvent.setup()
    const saves = holdSaves()
    const queryClient = client(profile())
    renderNameplate(queryClient)
    await user.click(screen.getByRole('button', { name: 'Pause animation' }))
    await act(async () => saves[0].reject())
    expect(wordmark()).toHaveAttribute('data-paused', 'true')

    act(() => {
      queryClient.setQueryData(queryKeys.auth.profile, profile(undefined, 8))
    })
    expect(wordmark()).toHaveAttribute('data-paused', 'false')
  })

  it('follows the account once the save is confirmed, on the same visit', async () => {
    notifyManager.setScheduler(callback => callback())
    const user = userEvent.setup()
    const saves = holdSaves()
    const queryClient = client(profile())
    renderNameplate(queryClient)
    await user.click(screen.getByRole('button', { name: 'Pause animation' }))
    await act(async () => saves[0].resolve())
    expect(wordmark()).toHaveAttribute('data-paused', 'true')

    // Played again in another tab, and the profile has caught up.
    act(() => {
      queryClient.setQueryData(queryKeys.auth.profile, profile({ nameplate_motion: true }))
    })
    expect(wordmark()).toHaveAttribute('data-paused', 'false')
  })

  it('keeps an unconfirmed press over the account while its save is in flight', async () => {
    notifyManager.setScheduler(callback => callback())
    const user = userEvent.setup()
    holdSaves()
    const queryClient = client(profile())
    renderNameplate(queryClient)
    await user.click(screen.getByRole('button', { name: 'Pause animation' }))

    // A profile read that predates the press lands meanwhile.
    act(() => {
      queryClient.setQueryData(queryKeys.auth.profile, profile({ nameplate_motion: true }))
    })
    expect(wordmark()).toHaveAttribute('data-paused', 'true')
  })

  it('toggles from what the page shows, not from what the account stores', async () => {
    notifyManager.setScheduler(callback => callback())
    const user = userEvent.setup()
    const saves = holdSaves()
    const queryClient = client(profile())
    renderNameplate(queryClient)
    await user.click(screen.getByRole('button', { name: 'Pause animation' }))
    await act(async () => saves[0].reject())
    // Shown paused; the account still stores on.
    expect(motionInCache(queryClient)).toBe(true)

    await user.click(screen.getByRole('button', { name: 'Play animation' }))
    expect(apiRequest).toHaveBeenLastCalledWith(
      expect.stringMatching(/\/auth\/preferences\/nameplate$/),
      { method: 'PATCH', body: JSON.stringify({ nameplate_motion: true }) }
    )
    expect(wordmark()).toHaveAttribute('data-paused', 'false')
  })

  it('follows the account on a later visit once the save went through', async () => {
    const user = userEvent.setup()
    const queryClient = client(profile())
    const first = renderNameplate(queryClient)
    await user.click(screen.getByRole('button', { name: 'Pause animation' }))
    await waitFor(() => expect(queryClient.isMutating()).toBe(0))
    first.unmount()

    // Played again elsewhere, and the profile has caught up.
    queryClient.setQueryData(queryKeys.auth.profile, profile({ nameplate_motion: true }))
    renderNameplate(queryClient)
    expect(wordmark()).toHaveAttribute('data-paused', 'false')
  })

  it('takes the failure bubble down after 3 seconds', async () => {
    vi.useFakeTimers()
    try {
      notifyManager.setScheduler(callback => callback())
      const saves = holdSaves()
      renderNameplate(client(profile()))
      await act(async () => {
        fireEvent.click(screen.getByRole('button', { name: 'Pause animation' }))
      })
      await act(async () => saves[0].reject())
      expect(screen.getByRole('alert')).toBeInTheDocument()

      act(() => vi.advanceTimersByTime(2999))
      expect(screen.getByRole('alert')).toBeInTheDocument()
      act(() => vi.advanceTimersByTime(1))
      expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    } finally {
      vi.useRealTimers()
    }
  })

  // Next keeps a page the person navigated away from mounted but hidden
  // (cacheComponents): its state survives, its effects are torn down, and
  // they run again when the person comes back. The page element is the same
  // one throughout, as it is there, so coming back re-renders nothing by
  // itself.
  describe('when a navigation hides the home and shows it again', () => {
    function renderLeavable(queryClient: QueryClient) {
      const page = <HomeNameplate />
      const routed = (mode: 'visible' | 'hidden') => <Activity mode={mode}>{page}</Activity>
      const view = renderWithProviders(routed('visible'), { queryClient })
      return {
        leave: () => view.rerender(routed('hidden')),
        comeBack: () => view.rerender(routed('visible')),
      }
    }

    /** Played again elsewhere, and the profile has caught up. */
    const accountNowPlays = (queryClient: QueryClient) =>
      act(() => {
        queryClient.setQueryData(queryKeys.auth.profile, profile({ nameplate_motion: true }))
      })

    beforeEach(() => notifyManager.setScheduler(callback => callback()))

    it('follows the account after a save that was confirmed while it was hidden', async () => {
      const user = userEvent.setup()
      const saves = holdSaves()
      const queryClient = client(profile())
      const home = renderLeavable(queryClient)
      await user.click(screen.getByRole('button', { name: 'Pause animation' }))
      home.leave()
      await act(async () => saves[0].resolve())
      home.comeBack()
      expect(wordmark()).toHaveAttribute('data-paused', 'true')

      accountNowPlays(queryClient)
      expect(wordmark()).toHaveAttribute('data-paused', 'false')
    })

    it('follows the account after a save that was confirmed once it was shown again', async () => {
      const user = userEvent.setup()
      const saves = holdSaves()
      const queryClient = client(profile())
      const home = renderLeavable(queryClient)
      await user.click(screen.getByRole('button', { name: 'Pause animation' }))
      home.leave()
      home.comeBack()
      await act(async () => saves[0].resolve())
      expect(wordmark()).toHaveAttribute('data-paused', 'true')

      accountNowPlays(queryClient)
      expect(wordmark()).toHaveAttribute('data-paused', 'false')
    })

    it('shows what the account stores when another surface changed it while it was hidden', async () => {
      const user = userEvent.setup()
      const saves = holdSaves()
      const queryClient = client(profile())
      const home = renderLeavable(queryClient)
      await user.click(screen.getByRole('button', { name: 'Pause animation' }))
      home.leave()
      await act(async () => saves[0].resolve())
      accountNowPlays(queryClient)
      home.comeBack()
      expect(wordmark()).toHaveAttribute('data-paused', 'false')
      expect(screen.getByRole('button', { name: 'Pause animation' })).toBeInTheDocument()
    })

    it('keeps the pause when the save fails while it is hidden', async () => {
      const user = userEvent.setup()
      const saves = holdSaves()
      const queryClient = client(profile())
      const home = renderLeavable(queryClient)
      await user.click(screen.getByRole('button', { name: 'Pause animation' }))
      home.leave()
      await act(async () => saves[0].reject())
      home.comeBack()
      expect(motionInCache(queryClient)).toBe(true)
      expect(wordmark()).toHaveAttribute('data-paused', 'true')
      expect(screen.getByRole('button', { name: 'Play animation' })).toBeInTheDocument()
    })
  })

  // The Settings card saves through the same hooks; a choice it could not
  // save is kept for the tab, and the home must show that choice too.
  describe('after a change made in Settings', () => {
    function SettingsSwitches() {
      const saveMotion = useSaveNameplatePreference('motion')
      const savePauseButton = useSaveNameplatePreference('pauseButton')
      return (
        <>
          <button onClick={() => saveMotion.mutate(false)}>Turn motion off</button>
          <button onClick={() => savePauseButton.mutate(false)}>Hide the button</button>
          <button onClick={() => savePauseButton.mutate(true)}>Show the button</button>
        </>
      )
    }

    function renderWithSettings(queryClient: QueryClient) {
      const settings = <SettingsSwitches />
      const home = <HomeNameplate />
      return renderWithProviders(
        <>
          {settings}
          {home}
        </>,
        { queryClient }
      )
    }

    beforeEach(() => notifyManager.setScheduler(callback => callback()))

    it('keeps a motion-off whose save failed: a still nameplate and the play button', async () => {
      const user = userEvent.setup()
      const saves = holdSaves()
      const queryClient = client(profile())
      renderWithSettings(queryClient)
      await user.click(screen.getByRole('button', { name: 'Turn motion off' }))
      await act(async () => saves[0].reject())

      expect(motionInCache(queryClient)).toBe(true)
      expect(wordmark()).toHaveAttribute('data-paused', 'true')
      expect(screen.getByRole('button', { name: 'Play animation' })).toBeInTheDocument()
    })

    it('keeps a hide whose save failed: no button', async () => {
      const user = userEvent.setup()
      const saves = holdSaves()
      const queryClient = client(profile())
      renderWithSettings(queryClient)
      await user.click(screen.getByRole('button', { name: 'Hide the button' }))
      expect(screen.queryByRole('button', { name: 'Pause animation' })).not.toBeInTheDocument()
      await act(async () => saves[0].reject())

      expect(
        resolveNameplatePreferences(queryClient.getQueryData(queryKeys.auth.profile)).pauseButton
      ).toBe(true)
      expect(screen.queryByRole('button', { name: 'Pause animation' })).not.toBeInTheDocument()
      // Hiding the button does not pause the motion.
      expect(wordmark()).toHaveAttribute('data-paused', 'false')
    })

    it('brings the button back when it is shown again', async () => {
      const user = userEvent.setup()
      const queryClient = client(profile({ nameplate_pause_button: false }))
      renderWithSettings(queryClient)
      expect(screen.queryByRole('button', { name: 'Pause animation' })).not.toBeInTheDocument()

      await user.click(screen.getByRole('button', { name: 'Show the button' }))
      expect(await screen.findByRole('button', { name: 'Pause animation' })).toBeInTheDocument()
    })
  })
})
