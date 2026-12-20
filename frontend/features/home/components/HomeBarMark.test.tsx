import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { act, fireEvent, screen, waitFor } from '@testing-library/react'
import { QueryClient } from '@tanstack/react-query'
import { renderWithProviders } from '@/test/utils'
import { queryKeys } from '@/lib/queryClient'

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
      data-tuning={JSON.stringify(props.rigTuning) ?? 'none'}
      className={String(props.className)}
    />
  ),
}))

const apiRequest = vi.fn()
vi.mock('@/lib/api', async importOriginal => ({
  ...(await importOriginal<object>()),
  apiRequest: (...args: unknown[]) => apiRequest(...args),
}))

import { HomeBarMark } from './HomeBarMark'
import { useSaveNameplatePreference } from '../hooks/useNameplatePreferences'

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

// Where the boxes are laid out: the bar's top edge and the mark's box. The
// bar is 56px tall with a 1px border and centres the 30px mark.
const layout = { barTop: 0, markTop: 12.5, markHeight: 30 }
const resizeCallbacks: ResizeObserverCallback[] = []

function renderMark(
  queryClient: QueryClient,
  { inBar = true }: { inBar?: boolean } = {},
  ui = <HomeBarMark className="max-w-test sm:hidden" />
) {
  return renderWithProviders(inBar ? <header>{ui}</header> : <div>{ui}</div>, { queryClient })
}

const wordmark = () => screen.getByTestId('wordmark')

describe('HomeBarMark', () => {
  let profileRead: { resolve: (value: unknown) => void }
  const OriginalResizeObserver = window.ResizeObserver

  beforeEach(() => {
    layout.barTop = 0
    layout.markTop = 12.5
    layout.markHeight = 30
    resizeCallbacks.length = 0
    window.ResizeObserver = class {
      constructor(callback: ResizeObserverCallback) {
        resizeCallbacks.push(callback)
      }
      observe() {}
      unobserve() {}
      disconnect() {}
    } as unknown as typeof ResizeObserver
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (
      this: HTMLElement
    ) {
      if (this.tagName === 'HEADER') return { top: layout.barTop, height: 56 } as DOMRect
      if (this.dataset.testid === 'wordmark') {
        return { top: layout.markTop, height: layout.markHeight } as DOMRect
      }
      return { top: 0, height: 0 } as DOMRect
    })
    apiRequest.mockReset()
    apiRequest.mockImplementation(
      () =>
        new Promise(resolve => {
          profileRead = { resolve }
        })
    )
  })

  afterEach(() => {
    window.ResizeObserver = OriginalResizeObserver
    vi.restoreAllMocks()
  })

  it('is the one-line bar mark as the rig, with the classes the bar gives it and no control', () => {
    renderMark(client(profile()))

    expect(wordmark()).toHaveAttribute('data-preset', 'bar')
    expect(wordmark()).toHaveAttribute('data-motion', 'rig')
    expect(wordmark()).toHaveAttribute('data-heading', 'false')
    expect(wordmark()).toHaveAttribute('data-lines', '["PSYCHIC HOMILY"]')
    expect(wordmark()).toHaveClass('max-w-test', 'sm:hidden')
    // Its wrapper draws no box, so the mark stays the link's flex item.
    expect(wordmark().parentElement).toHaveClass('contents')
    expect(screen.queryByRole('button')).not.toBeInTheDocument()
  })

  it('has no timed strikes, and strikes from the bar top edge, measured from the layout', () => {
    renderMark(client(profile()))
    expect(JSON.parse(wordmark().dataset.tuning!)).toEqual({
      timedStrikes: false,
      strikeOriginAbove: 12.5,
    })
  })

  it('measures from where the bar is, not from the top of the viewport', () => {
    layout.barTop = 100
    layout.markTop = 112.5
    renderMark(client(profile()))
    expect(JSON.parse(wordmark().dataset.tuning!).strikeOriginAbove).toBe(12.5)
  })

  it('holds the rig while the mark has no box, and measures once it has one', () => {
    layout.markHeight = 0
    renderMark(client(profile()))
    expect(wordmark()).toHaveAttribute('data-held', 'true')
    expect(JSON.parse(wordmark().dataset.tuning!)).toEqual({ timedStrikes: false })

    layout.markHeight = 30
    act(() => {
      for (const callback of resizeCallbacks) callback([], {} as ResizeObserver)
    })
    expect(wordmark()).toHaveAttribute('data-held', 'false')
    expect(JSON.parse(wordmark().dataset.tuning!).strikeOriginAbove).toBe(12.5)
  })

  it('outside a bar, runs from the default strike origin and says so in development', () => {
    const consoleError = vi.spyOn(console, 'error').mockImplementation(() => {})
    renderMark(client(profile()), { inBar: false })
    expect(wordmark()).toHaveAttribute('data-held', 'false')
    expect(JSON.parse(wordmark().dataset.tuning!)).toEqual({ timedStrikes: false })
    expect(consoleError).toHaveBeenCalledWith(expect.stringContaining('no wordmark inside a <header>'))
  })

  it('holds the still frame until the profile has answered, then follows the account', async () => {
    renderMark(client())
    expect(wordmark()).toHaveAttribute('data-held', 'true')
    expect(wordmark()).toHaveAttribute('data-paused', 'true')

    await act(async () => profileRead.resolve(profile({ nameplate_motion: false })))
    await waitFor(() => expect(wordmark()).toHaveAttribute('data-held', 'false'))
    expect(wordmark()).toHaveAttribute('data-paused', 'true')
  })

  it('runs for an account that never stored a preference', () => {
    renderMark(client(profile()))
    expect(wordmark()).toHaveAttribute('data-held', 'false')
    expect(wordmark()).toHaveAttribute('data-paused', 'false')
  })

  it('is still for an account that turned motion off, and ignores the pause button setting', () => {
    renderMark(client(profile({ nameplate_motion: false })))
    expect(wordmark()).toHaveAttribute('data-held', 'false')
    expect(wordmark()).toHaveAttribute('data-paused', 'true')

    renderMark(client(profile({ nameplate_pause_button: false })))
    expect(screen.getAllByTestId('wordmark')[1]).toHaveAttribute('data-paused', 'false')
  })

  it('shows the choice the Settings card shows: a failed "motion off" keeps it still for the tab', async () => {
    let failSave: (error: Error) => void = () => {}
    apiRequest.mockImplementation((_endpoint: string, options?: { method?: string }) =>
      options?.method === 'PATCH'
        ? new Promise((_resolve, reject) => {
            failSave = reject
          })
        : new Promise(() => {})
    )
    function SettingsSwitch() {
      const saveMotion = useSaveNameplatePreference('motion')
      return <button onClick={() => saveMotion.mutate(false)}>Motion off</button>
    }
    const queryClient = client(profile())
    renderMark(
      queryClient,
      {},
      <>
        <HomeBarMark />
        <SettingsSwitch />
      </>
    )
    expect(wordmark()).toHaveAttribute('data-paused', 'false')

    await act(async () => fireEvent.click(screen.getByRole('button', { name: 'Motion off' })))
    await waitFor(() => expect(wordmark()).toHaveAttribute('data-paused', 'true'))

    await act(async () => failSave(new Error('Service unavailable')))
    // The account is back to on; the shown value is the failed choice.
    await waitFor(() =>
      expect(queryClient.getMutationCache().getAll().at(-1)?.state.status).toBe('error')
    )
    expect(wordmark()).toHaveAttribute('data-paused', 'true')
  })
})
