import { describe, it, expect } from 'vitest'
import { gaussianTaps } from './webgl2GaussianBlur'

/** The kernel the taps stand for, per texel offset, rebuilt from the pairs:
 *  each pair's weight split back over its two texels by its offset. */
function expandedKernel(sigma: number): Map<number, number> {
  const { weights, offsets, pairs } = gaussianTaps(sigma)
  const kernel = new Map<number, number>([[0, weights[0]]])
  for (let i = 1; i < pairs; i++) {
    const near = Math.floor(offsets[i])
    const share = offsets[i] - near
    kernel.set(near, (kernel.get(near) ?? 0) + weights[i] * (1 - share))
    kernel.set(near + 1, (kernel.get(near + 1) ?? 0) + weights[i] * share)
  }
  return kernel
}

describe('gaussianTaps', () => {
  it('sums to one across both sides of the kernel', () => {
    for (const sigma of [1, 2.5, 5, 10, 20]) {
      const { weights, pairs } = gaussianTaps(sigma)
      let total = weights[0]
      for (let i = 1; i < pairs; i++) total += 2 * weights[i]
      expect(total).toBeCloseTo(1, 6)
    }
  })

  it('stands for the discrete Gaussian of the given sigma, out to three sigma', () => {
    const sigma = 10
    const kernel = expandedKernel(sigma)
    const reach = Math.ceil(3 * sigma)
    let norm = 0
    for (let k = -reach; k <= reach; k++) norm += Math.exp(-(k * k) / (2 * sigma * sigma))
    for (let k = 0; k <= reach; k++) {
      const expected = Math.exp(-(k * k) / (2 * sigma * sigma)) / norm
      expect(kernel.get(k) ?? 0).toBeCloseTo(expected, 6)
    }
  })

  it('copies the source at sigma 0', () => {
    const { weights, pairs } = gaussianTaps(0)
    expect(pairs).toBe(1)
    expect(weights[0]).toBe(1)
  })

  it('caps the kernel at the taps the shader has', () => {
    const { pairs } = gaussianTaps(500)
    expect(pairs).toBeLessThanOrEqual(32)
  })
})
