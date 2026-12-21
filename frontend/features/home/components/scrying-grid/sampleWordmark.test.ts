import { afterEach, describe, expect, it, vi } from 'vitest'
import { sampleWordmark } from './sampleWordmark'

describe('sampleWordmark', () => {
  afterEach(() => {
    vi.restoreAllMocks()
  })

  // A GPU-backed canvas makes its one getImageData wait on a readback from the
  // GPU process, on the main thread, while the home page mounts.
  it('samples from a CPU-backed canvas', () => {
    const getContext = vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(null)

    sampleWordmark(200, 80, { lines: ['PSYCHIC', 'HOMILY'], fontFamily: 'sans-serif' })

    expect(getContext).toHaveBeenCalledWith('2d', { willReadFrequently: true })
  })
})
