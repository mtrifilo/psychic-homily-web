import { Activity, StrictMode, useRef } from 'react'
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, renderHook, act } from '@testing-library/react'
import type { AuthStatus } from '@/lib/context/AuthContext'
import { useAuthGatedAction, type GatedReplay } from './useAuthGatedAction'
import { PENDING_ACTION_WINDOW_MS, followPendingAction } from './pendingGatedAction'

const STORAGE_KEY = 'ph-pending-gated-action'

const REPLAY: GatedReplay = {
  target: { entityType: 'artists', entityId: 3 },
  isReady: true,
  isDone: false,
  run: () => Promise.resolve(),
}

const mockPush = vi.fn()
let mockPathname = '/artists/calexico'

vi.mock('next/navigation', () => ({
  useRouter: () => ({ push: mockPush, replace: vi.fn() }),
  usePathname: () => mockPathname,
}))

let mockAuthStatus: AuthStatus = 'authenticated'
let mockViewerId = '1'
vi.mock('@/lib/context/AuthContext', async () => {
  const { deriveMockAuthSignals } = await import('@/test/authFixture')
  return {
    useAuthContext: () =>
      deriveMockAuthSignals({
        authStatus: mockAuthStatus,
        user: mockAuthStatus === 'authenticated' ? { id: mockViewerId } : null,
      }),
  }
})

function setLocation(url: string) {
  window.history.replaceState({}, '', url)
}

describe('useAuthGatedAction', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockPathname = '/artists/calexico'
    mockAuthStatus = 'authenticated'
    window.sessionStorage.clear()
    setLocation('/')
  })

  it('runs the action for a settled authenticated viewer', () => {
    const action = vi.fn()
    const { result } = renderHook(() => useAuthGatedAction('save', action, REPLAY))

    act(() => result.current.onClick())

    expect(action).toHaveBeenCalledTimes(1)
    expect(mockPush).not.toHaveBeenCalled()
  })

  it('routes a settled-anonymous viewer to sign-in, naming the intent, instead of acting', () => {
    mockAuthStatus = 'anonymous'
    const action = vi.fn()
    const { result } = renderHook(() => useAuthGatedAction('save', action, REPLAY))

    act(() => result.current.onClick())

    expect(action).not.toHaveBeenCalled()
    expect(mockPush).toHaveBeenCalledWith(
      '/auth?returnTo=%2Fartists%2Fcalexico&intent=save'
    )
  })

  // The home page is a destination `buildAuthHref` drops, so the intent is the
  // only parameter left and still has to arrive.
  it('keeps the intent when there is no returnTo to carry', () => {
    mockAuthStatus = 'anonymous'
    mockPathname = '/'
    const { result } = renderHook(() => useAuthGatedAction('save', vi.fn(), REPLAY))

    act(() => result.current.onClick())

    expect(mockPush).toHaveBeenCalledWith('/auth?intent=save')
  })

  // The defect this hook exists to make unrepeatable: the redirect cannot tell
  // "no session" from "profile in flight", so acting on the unsettled window
  // sends a signed-in viewer to the sign-in form.
  it('neither acts nor redirects while auth is unsettled', () => {
    mockAuthStatus = 'pending'
    const action = vi.fn()
    const { result } = renderHook(() => useAuthGatedAction('save', action, REPLAY))

    act(() => result.current.onClick())

    expect(action).not.toHaveBeenCalled()
    expect(mockPush).not.toHaveBeenCalled()
  })

  // The drift PSY-1985 found: four of the nine hand-rolled copies sent the
  // bare pathname, so a reader who clicked from a filtered list came back to
  // the unfiltered page.
  it('carries the query string into returnTo', () => {
    mockAuthStatus = 'anonymous'
    mockPathname = '/shows'
    setLocation('/shows?city=phoenix&when=weekend')
    const { result } = renderHook(() => useAuthGatedAction('save', vi.fn(), REPLAY))

    act(() => result.current.onClick())

    expect(mockPush).toHaveBeenCalledWith(
      '/auth?returnTo=%2Fshows%3Fcity%3Dphoenix%26when%3Dweekend&intent=save'
    )
  })

  it('returns to the page the control names instead of the current one', () => {
    mockAuthStatus = 'anonymous'
    mockPathname = '/'
    setLocation('/?city=phoenix')
    const { result } = renderHook(() =>
      useAuthGatedAction('save', vi.fn(), { ...REPLAY, returnPath: '/shows/example' })
    )

    act(() => result.current.onClick())

    expect(mockPush).toHaveBeenCalledWith(
      '/auth?returnTo=%2Fshows%2Fexample&intent=save'
    )
    expect(JSON.parse(window.sessionStorage.getItem(STORAGE_KEY)!)).toMatchObject({
      path: '/shows/example',
      pressedOn: '/',
    })
  })

  it('leaves an OAuth link result out of returnTo', () => {
    mockAuthStatus = 'anonymous'
    mockPathname = '/profile'
    setLocation('/profile?tab=settings&oauth_link=connected')
    const { result } = renderHook(() => useAuthGatedAction('save', vi.fn(), REPLAY))

    act(() => result.current.onClick())

    expect(mockPush).toHaveBeenCalledWith(
      '/auth?returnTo=%2Fprofile%3Ftab%3Dsettings&intent=save'
    )
  })

  it('suppresses the event default and propagation before it branches', () => {
    const preventDefault = vi.fn()
    const stopPropagation = vi.fn()
    const { result } = renderHook(() => useAuthGatedAction('save', vi.fn(), REPLAY))

    act(() => result.current.onClick({ preventDefault, stopPropagation }))

    expect(preventDefault).toHaveBeenCalledTimes(1)
    expect(stopPropagation).toHaveBeenCalledTimes(1)
  })

  // A dialog offers Sign in and Create account as separate buttons: both carry
  // the same returnTo, and only the Create account one names the intent.
  it('hands an anonymous override both hrefs, the intent on Create account only', () => {
    mockAuthStatus = 'anonymous'
    mockPathname = '/shows/example'
    setLocation('/shows/example?tab=bill')
    const onAnonymous = vi.fn()
    const { result } = renderHook(() =>
      useAuthGatedAction('report', vi.fn(), REPLAY, onAnonymous)
    )

    act(() => result.current.onClick())

    expect(onAnonymous).toHaveBeenCalledWith({
      signInHref: '/auth?returnTo=%2Fshows%2Fexample%3Ftab%3Dbill',
      createAccountHref:
        '/auth?returnTo=%2Fshows%2Fexample%3Ftab%3Dbill&intent=report',
      rememberAction: expect.any(Function),
    })
    expect(mockPush).not.toHaveBeenCalled()
  })

  it('does not reach an anonymous override from the unsettled window', () => {
    mockAuthStatus = 'pending'
    const onAnonymous = vi.fn()
    const { result } = renderHook(() =>
      useAuthGatedAction('report', vi.fn(), REPLAY, onAnonymous)
    )

    act(() => result.current.onClick())

    expect(onAnonymous).not.toHaveBeenCalled()
  })

  // The render-time recovery link a control shows after a 401 is for a viewer
  // who had a session, so it opens on Sign in.
  it('builds a sign-in href for here that names no intent', () => {
    mockPathname = '/venues/rebel-lounge'
    setLocation('/venues/rebel-lounge')
    const { result } = renderHook(() => useAuthGatedAction('confirm', vi.fn(), REPLAY))

    expect(result.current.buildSignInHrefForHere()).toBe(
      '/auth?returnTo=%2Fvenues%2Frebel-lounge'
    )
  })
})

describe('finishing a signed-out press on return', () => {
  const run = vi.fn<() => Promise<unknown> | 'shown'>()
  const action = vi.fn()

  beforeEach(() => {
    vi.useFakeTimers()
    vi.clearAllMocks()
    run.mockReset().mockResolvedValue(undefined)
    window.sessionStorage.clear()
    mockPathname = '/artists/calexico'
    mockAuthStatus = 'anonymous'
    mockViewerId = '1'
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  function useControl(overrides: Partial<GatedReplay> = {}) {
    return useAuthGatedAction('follow', action, { ...REPLAY, run, ...overrides })
  }

  /** Presses the control signed out and leaves for `/auth`. */
  function pressSignedOut() {
    const { result, unmount } = renderHook(() => useControl())
    act(() => result.current.onClick())
    expect(window.sessionStorage.getItem(STORAGE_KEY)).not.toBeNull()
    unmount()
    followPendingAction('/auth', 'anonymous')
  }

  async function comeBack(overrides: Partial<GatedReplay> = {}) {
    mockAuthStatus = 'authenticated'
    const rendered = renderHook(() => useControl(overrides))
    await act(async () => vi.advanceTimersByTimeAsync(0))
    return rendered
  }

  it('runs once, without the click action, and says it is done', async () => {
    pressSignedOut()
    const { result } = await comeBack()

    expect(run).toHaveBeenCalledTimes(1)
    expect(action).not.toHaveBeenCalled()
    expect(result.current.note).toMatchObject({ status: 'done' })
  })

  it('does not run a second time on a later visit', async () => {
    pressSignedOut()
    const { unmount } = await comeBack()
    unmount()
    const { result } = await comeBack()

    expect(run).toHaveBeenCalledTimes(1)
    expect(result.current.note).toBeNull()
  })

  it('has left storage before the action runs', async () => {
    pressSignedOut()
    let stored: string | null = 'unread'
    run.mockImplementation(async () => {
      stored = window.sessionStorage.getItem(STORAGE_KEY)
    })
    await comeBack()

    expect(stored).toBeNull()
  })

  it('runs once under strict mode, which mounts every effect twice', async () => {
    pressSignedOut()
    mockAuthStatus = 'authenticated'
    renderHook(() => useControl(), { wrapper: StrictMode })
    await act(async () => vi.advanceTimersByTimeAsync(0))

    expect(run).toHaveBeenCalledTimes(1)
  })

  it('runs once when two controls act on the same entity', async () => {
    pressSignedOut()
    mockAuthStatus = 'authenticated'
    renderHook(() => [useControl(), useControl()])
    await act(async () => vi.advanceTimersByTimeAsync(0))

    expect(run).toHaveBeenCalledTimes(1)
  })

  it('leaves the action to a control that is displayed', async () => {
    pressSignedOut()
    mockAuthStatus = 'authenticated'
    const ran: string[] = []
    function Control({ name, displayed }: { name: string; displayed: boolean }) {
      const anchorRef = useRef<HTMLButtonElement>(null)
      useControl({
        anchorRef,
        run: async () => {
          ran.push(name)
        },
      })
      return (
        <button
          ref={node => {
            anchorRef.current = node
            if (node) node.checkVisibility = () => displayed
          }}
        />
      )
    }
    render(
      <>
        <Control name="phone layout" displayed={false} />
        <Control name="desktop layout" displayed />
      </>
    )
    await act(async () => vi.advanceTimersByTimeAsync(0))

    expect(ran).toEqual(['desktop layout'])
  })

  // Next keeps the page the viewer left mounted inside a hidden Activity, and
  // the sign-in settles while it is hidden.
  it('waits for a page kept mounted but hidden to be shown', async () => {
    let press = () => {}
    function Page() {
      const { onClick } = useControl()
      press = () => onClick()
      return null
    }
    const view = (mode: 'visible' | 'hidden') => (
      <Activity mode={mode}>
        <Page />
      </Activity>
    )
    const { rerender } = render(view('visible'))
    act(() => press())
    rerender(view('hidden'))
    followPendingAction('/auth', 'anonymous')
    mockAuthStatus = 'authenticated'
    rerender(view('hidden'))
    await act(async () => vi.advanceTimersByTimeAsync(0))
    expect(run).not.toHaveBeenCalled()

    rerender(view('visible'))
    await act(async () => vi.advanceTimersByTimeAsync(0))
    expect(run).toHaveBeenCalledTimes(1)

    rerender(view('hidden'))
    rerender(view('visible'))
    await act(async () => vi.advanceTimersByTimeAsync(0))
    expect(run).toHaveBeenCalledTimes(1)
  })

  it('does not run on another page', async () => {
    pressSignedOut()
    mockPathname = '/artists'
    await comeBack()

    expect(run).not.toHaveBeenCalled()
  })

  it('does not run after the window', async () => {
    pressSignedOut()
    vi.advanceTimersByTime(PENDING_ACTION_WINDOW_MS)
    await comeBack()

    expect(run).not.toHaveBeenCalled()
  })

  it('waits out an unsettled viewer, then runs', async () => {
    pressSignedOut()
    mockAuthStatus = 'pending'
    const { rerender } = renderHook(() => useControl())
    await act(async () => vi.advanceTimersByTimeAsync(60_000))
    expect(run).not.toHaveBeenCalled()

    mockAuthStatus = 'authenticated'
    rerender()
    await act(async () => vi.advanceTimersByTimeAsync(0))
    expect(run).toHaveBeenCalledTimes(1)
  })

  it('stays put for a viewer who comes back still signed out', async () => {
    pressSignedOut()
    renderHook(() => useControl())
    await act(async () => vi.advanceTimersByTimeAsync(60_000))

    expect(run).not.toHaveBeenCalled()
  })

  it('sends nothing for something the viewer already has, and says so', async () => {
    pressSignedOut()
    const { result } = await comeBack({ isDone: true })

    expect(run).not.toHaveBeenCalled()
    expect(action).not.toHaveBeenCalled()
    expect(result.current.note).toMatchObject({ status: 'done' })
  })

  it('waits for the control to know its own state', async () => {
    pressSignedOut()
    mockAuthStatus = 'authenticated'
    const { rerender } = renderHook(
      (props: { isReady: boolean; isDone: boolean }) => useControl(props),
      { initialProps: { isReady: false, isDone: false } }
    )
    await act(async () => vi.advanceTimersByTimeAsync(1000))
    expect(run).not.toHaveBeenCalled()

    rerender({ isReady: true, isDone: true })
    await act(async () => vi.advanceTimersByTimeAsync(0))
    expect(run).not.toHaveBeenCalled()
    expect(window.sessionStorage.getItem(STORAGE_KEY)).toBeNull()
  })

  it('runs anyway when that state never arrives', async () => {
    pressSignedOut()
    await comeBack({ isReady: false })
    expect(run).not.toHaveBeenCalled()
    await act(async () => vi.advanceTimersByTimeAsync(4000))

    expect(run).toHaveBeenCalledTimes(1)
  })

  it('is dropped by a signed-in press on the same control', async () => {
    pressSignedOut()
    const { result, rerender } = renderHook(
      (props: { isReady: boolean }) => useControl(props),
      { initialProps: { isReady: false } }
    )
    mockAuthStatus = 'authenticated'
    rerender({ isReady: false })
    act(() => result.current.onClick())
    rerender({ isReady: true })
    await act(async () => vi.advanceTimersByTimeAsync(4000))

    expect(action).toHaveBeenCalledTimes(1)
    expect(run).not.toHaveBeenCalled()
  })

  it('survives a signed-in press on another control', async () => {
    pressSignedOut()
    mockAuthStatus = 'authenticated'
    const { result, rerender } = renderHook(
      (props: { isReady: boolean }) => ({
        pressed: useControl(props),
        other: useControl({ target: { entityType: 'venues', entityId: 9 } }),
      }),
      { initialProps: { isReady: false } }
    )
    act(() => result.current.other.onClick())
    rerender({ isReady: true })
    await act(async () => vi.advanceTimersByTimeAsync(0))

    expect(run).toHaveBeenCalledTimes(1)
    expect(result.current.pressed.note).toMatchObject({ status: 'done' })
  })

  it.each([
    ['success', () => Promise.resolve()],
    ['refusal', () => Promise.reject(new Error('500'))],
  ])('says nothing about a %s a later press has overtaken', async (_, settle) => {
    let release = () => {}
    run.mockImplementation(async () => {
      await new Promise<void>(resolve => {
        release = resolve
      })
      return settle()
    })
    pressSignedOut()
    const { result } = await comeBack()
    expect(run).toHaveBeenCalledTimes(1)

    act(() => result.current.onClick())
    await act(async () => release())

    expect(result.current.note).toBeNull()
  })

  // An edited entry is only ever compared with what a mounted control already
  // holds, so naming anything else reaches nothing.
  it.each([
    ['another verb', { verb: 'save' }],
    ['another entity', { entityId: '4' }],
    ['a path-shaped entity', { entityId: '3/../../admin' }],
  ])('does nothing with an entry edited to name %s', async (_, edit) => {
    pressSignedOut()
    const stored = JSON.parse(window.sessionStorage.getItem(STORAGE_KEY)!)
    window.sessionStorage.setItem(
      STORAGE_KEY,
      JSON.stringify({ ...stored, ...edit })
    )
    await comeBack()

    expect(run).not.toHaveBeenCalled()
  })

  it('keeps a refusal up, and tries again only when asked', async () => {
    run.mockRejectedValue(new Error('429'))
    pressSignedOut()
    const { result } = await comeBack()
    expect(result.current.note).toMatchObject({ status: 'failed', attempt: 1 })
    await act(async () => vi.advanceTimersByTimeAsync(60_000))
    expect(run).toHaveBeenCalledTimes(1)
    expect(result.current.note).toMatchObject({ status: 'failed' })

    await act(async () => result.current.note!.retry())
    expect(run).toHaveBeenCalledTimes(2)
    expect(result.current.note).toMatchObject({
      status: 'failed',
      attempt: 2,
      isRetrying: false,
    })

    run.mockResolvedValue(undefined)
    await act(async () => result.current.note!.retry())
    expect(result.current.note).toMatchObject({ status: 'done' })
  })

  it('sends one request for two presses of Try again', async () => {
    run.mockRejectedValueOnce(new Error('500'))
    pressSignedOut()
    const { result } = await comeBack()
    await act(async () => {
      result.current.note!.retry()
      result.current.note!.retry()
    })

    expect(run).toHaveBeenCalledTimes(2)
  })

  it('adds no note when the control has shown the outcome itself', async () => {
    run.mockReturnValue('shown')
    pressSignedOut()
    const { result } = await comeBack()

    expect(run).toHaveBeenCalledTimes(1)
    expect(result.current.note).toBeNull()
  })

  it('shows a note to no other account', async () => {
    run.mockRejectedValue(new Error('500'))
    pressSignedOut()
    const { result, rerender } = await comeBack()
    expect(result.current.note).not.toBeNull()

    mockViewerId = '2'
    rerender()
    expect(result.current.note).toBeNull()
  })

  describe('room for the note', () => {
    const WINDOW_HEIGHT = 800

    /** Comes back to a control whose edges are at these heights. */
    async function comeBackTo(top: number, bottom: number) {
      vi.stubGlobal('innerHeight', WINDOW_HEIGHT)
      const scrollIntoView = vi.fn()
      const control = document.createElement('button')
      control.scrollIntoView = scrollIntoView
      control.getBoundingClientRect = () => ({ top, bottom }) as DOMRect
      pressSignedOut()
      await comeBack({ anchorRef: { current: control } })
      expect(run).toHaveBeenCalledTimes(1)
      return scrollIntoView
    }
    afterEach(() => {
      vi.unstubAllGlobals()
    })

    it('scrolls for a control above or below the window', async () => {
      expect(await comeBackTo(-60, -20)).toHaveBeenCalled()
      run.mockClear()
      mockAuthStatus = 'anonymous'
      expect(await comeBackTo(2000, 2040)).toHaveBeenCalled()
    })

    it('scrolls for a control in view too low for a note beneath it', async () => {
      expect(await comeBackTo(700, 740)).toHaveBeenCalledWith({
        block: 'center',
      })
    })

    it('leaves the page alone when the note fits', async () => {
      expect(await comeBackTo(300, 340)).not.toHaveBeenCalled()
    })
  })

  // The dialog offers a choice, and a viewer who cancels it has not asked for
  // anything.
  it('remembers a prompted action only once sign-in is chosen', () => {
    const onAnonymous = vi.fn()
    const { result } = renderHook(() =>
      useAuthGatedAction('report', action, REPLAY, onAnonymous)
    )
    act(() => result.current.onClick())
    expect(window.sessionStorage.getItem(STORAGE_KEY)).toBeNull()

    act(() => onAnonymous.mock.calls[0][0].rememberAction())
    expect(window.sessionStorage.getItem(STORAGE_KEY)).not.toBeNull()
  })
})
