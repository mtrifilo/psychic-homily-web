/**
 * A separable Gaussian blur on the GPU: the blur CSS `blur(σ)` and Canvas 2D's
 * `filter` draw, in every browser with WebGL2 (Safari has no canvas filter).
 * Two passes, each sampling pairs of texels between their centres so linear
 * filtering does half the taps. Kept free of anything rig-specific so other
 * WebGL2 drawing can reuse it.
 */

import { createProgram, type RenderTarget } from './webgl2Program'

/** Tap pairs per pass, the centre included: a σ up to about 20 px. */
const MAX_PAIRS = 32
/** The kernel reaches this many standard deviations each side. */
const KERNEL_REACH = 3

const VERTEX = `#version 300 es
layout(location = 0) in vec2 a_corner;
out vec2 v_uv;
void main() {
  v_uv = a_corner * 0.5 + 0.5;
  gl_Position = vec4(a_corner, 0.0, 1.0);
}`

const FRAGMENT = `#version 300 es
precision highp float;
uniform sampler2D u_source;
uniform vec2 u_step;
uniform float u_weights[${MAX_PAIRS}];
uniform float u_offsets[${MAX_PAIRS}];
uniform int u_pairs;
in vec2 v_uv;
out vec4 outColour;
void main() {
  vec4 sum = texture(u_source, v_uv) * u_weights[0];
  for (int i = 1; i < ${MAX_PAIRS}; i++) {
    if (i >= u_pairs) break;
    vec2 d = u_step * u_offsets[i];
    sum += (texture(u_source, v_uv + d) + texture(u_source, v_uv - d)) * u_weights[i];
  }
  outColour = sum;
}`

/** The centre weight, then one weight and texel offset per merged pair of
 *  taps, normalised so the whole kernel sums to 1. */
export function gaussianTaps(sigma: number): { weights: Float32Array; offsets: Float32Array; pairs: number } {
  const weights = new Float32Array(MAX_PAIRS)
  const offsets = new Float32Array(MAX_PAIRS)
  const reach = Math.min((MAX_PAIRS - 1) * 2, Math.ceil(KERNEL_REACH * sigma))
  if (!(sigma > 0) || reach < 1) {
    weights[0] = 1
    return { weights, offsets, pairs: 1 }
  }
  const tap = (k: number) => (k > reach ? 0 : Math.exp(-(k * k) / (2 * sigma * sigma)))
  let total = tap(0)
  for (let k = 1; k <= reach; k++) total += 2 * tap(k)
  weights[0] = tap(0) / total
  let pairs = 1
  for (let k = 1; k <= reach; k += 2) {
    const a = tap(k)
    const b = tap(k + 1)
    weights[pairs] = (a + b) / total
    offsets[pairs] = (k * a + (k + 1) * b) / (a + b)
    pairs++
  }
  return { weights, offsets, pairs }
}

export interface GaussianBlur {
  /** Blurs `target` in place by `sigma` px, using `scratch` (the same size)
   *  between the passes. Leaves the default framebuffer bound and blending
   *  off; the caller sets its own viewport and state after. */
  blur(target: RenderTarget, scratch: RenderTarget, sigma: number): void
  dispose(): void
}

export function createGaussianBlur(gl: WebGL2RenderingContext): GaussianBlur {
  const program = createProgram(gl, VERTEX, FRAGMENT)
  const quad = gl.createBuffer()
  gl.bindBuffer(gl.ARRAY_BUFFER, quad)
  gl.bufferData(gl.ARRAY_BUFFER, new Float32Array([-1, -1, 1, -1, -1, 1, 1, 1]), gl.STATIC_DRAW)
  const vao = gl.createVertexArray()
  gl.bindVertexArray(vao)
  gl.enableVertexAttribArray(0)
  gl.vertexAttribPointer(0, 2, gl.FLOAT, false, 0, 0)
  gl.bindVertexArray(null)
  gl.bindBuffer(gl.ARRAY_BUFFER, null)
  const uniform = (name: string) => gl.getUniformLocation(program, name)
  const uSource = uniform('u_source')
  const uStep = uniform('u_step')
  const uWeights = uniform('u_weights')
  const uOffsets = uniform('u_offsets')
  const uPairs = uniform('u_pairs')

  const pass = (from: RenderTarget, to: RenderTarget, stepX: number, stepY: number) => {
    gl.bindFramebuffer(gl.FRAMEBUFFER, to.framebuffer)
    gl.viewport(0, 0, to.width, to.height)
    gl.bindTexture(gl.TEXTURE_2D, from.texture)
    gl.uniform2f(uStep, stepX, stepY)
    gl.drawArrays(gl.TRIANGLE_STRIP, 0, 4)
  }

  return {
    blur(target, scratch, sigma) {
      const { weights, offsets, pairs } = gaussianTaps(sigma)
      gl.disable(gl.BLEND)
      gl.useProgram(program)
      gl.bindVertexArray(vao)
      gl.activeTexture(gl.TEXTURE0)
      gl.uniform1i(uSource, 0)
      gl.uniform1fv(uWeights, weights)
      gl.uniform1fv(uOffsets, offsets)
      gl.uniform1i(uPairs, pairs)
      pass(target, scratch, 1 / target.width, 0)
      pass(scratch, target, 0, 1 / target.height)
      gl.bindTexture(gl.TEXTURE_2D, null)
      gl.bindVertexArray(null)
      gl.bindFramebuffer(gl.FRAMEBUFFER, null)
    },
    dispose() {
      gl.deleteProgram(program)
      gl.deleteBuffer(quad)
      gl.deleteVertexArray(vao)
    },
  }
}
