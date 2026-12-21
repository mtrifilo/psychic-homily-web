import { afterEach, describe, expect, it, vi } from 'vitest'
import { sampleWordmark } from './sampleWordmark'

describe('sampleWordmark', () => {
  afterEach(() => {
    vi.restoreAllMocks()
  })

  // A GPU-backed canvas makes its one getImageData wait on a readback from the
  // GPU process, on the main thread, while the home page mounts. A canvas's
  // context attributes are fixed by its first getContext call, so the option
  // must be on that call.
  it('creates its canvas CPU-backed, on its first getContext call', () => {
    const getContext = vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(null)

    sampleWordmark(200, 80, { lines: ['PSYCHIC', 'HOMILY'], fontFamily: 'sans-serif' })

    expect(getContext).toHaveBeenCalledTimes(1)
    expect(getContext).toHaveBeenNthCalledWith(1, '2d', { willReadFrequently: true })
  })
})
