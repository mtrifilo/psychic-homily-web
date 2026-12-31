import { describe, it, expect, vi, afterEach } from 'vitest'
import * as Sentry from '@sentry/nextjs'
import { attachReplay } from './instrumentation-replay'

// attachReplay lives in the lazy chunk (PSY-1091). It must preserve the privacy
// posture (mask all text, block all media) when it wires replay in.
const replayIntegrationFn = vi.fn((options) => ({ name: 'Replay', options }))

vi.mock('@sentry/nextjs', () => ({
  addIntegration: vi.fn(),
  replayIntegration: (options: unknown) => replayIntegrationFn(options),
}))

describe('instrumentation-replay.ts', () => {
  afterEach(() => {
    vi.clearAllMocks()
  })

  it('adds a masked, media-blocked replay integration', () => {
    attachReplay()

    expect(replayIntegrationFn).toHaveBeenCalledWith(
      expect.objectContaining({
        maskAllText: true,
        blockAllMedia: true,
      })
    )
    expect(Sentry.addIntegration).toHaveBeenCalledWith(
      expect.objectContaining({ name: 'Replay' })
    )
  })

  it('records other errors, not requests that got no answer', () => {
    attachReplay()
    const { beforeErrorSampling } = replayIntegrationFn.mock.calls[0][0]

    expect(beforeErrorSampling({})).toBe(true)
    expect(
      beforeErrorSampling({ tags: { error_type: 'network_failure' } })
    ).toBe(false)
  })
})
