import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { act, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient } from '@tanstack/react-query'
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

const REDUCED_MOTION_QUERY = '(prefers-reduced-motion: reduce)'

/** The profile payload as the backend sends it: an account that never
 *  stored a preference has no `preferences` object at all. */
function profile(preferences?: Record<string, unknown>) {
  return { success: true, user: { id: 7, ...(preferences ? { preferences } : {}) } }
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
    const user = userEvent.setup()
    let failSave!: () => void
    apiRequest.mockImplementation(
      () =>
        new Promise((_resolve, reject) => {
          failSave = () => reject(new Error('Service unavailable'))
        })
    )
    const queryClient = client(profile())
    const first = renderNameplate(queryClient)
    await user.click(screen.getByRole('button', { name: 'Pause animation' }))
    first.unmount()

    renderNameplate(queryClient)
    await act(async () => failSave())
    // The cache is back at the stored value, which is on...
    expect(
      resolveNameplatePreferences(queryClient.getQueryData(queryKeys.auth.profile)).motion
    ).toBe(true)
    // ...and the motion the person paused stays paused.
    expect(wordmark()).toHaveAttribute('data-paused', 'true')
    expect(screen.getByRole('button', { name: 'Play animation' })).toBeInTheDocument()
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
})
