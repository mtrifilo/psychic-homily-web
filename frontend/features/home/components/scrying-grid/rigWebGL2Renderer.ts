/**
 * WebGL2 drawing of the wordmark rig: the frame rigRender.ts draws in Canvas
 * 2D (the look is shared through rigLook.ts), with the resting halo blurred by
 * a true Gaussian on the GPU in every browser, Safari included.
 *
 * Each frame is four draws at most: the halo texture, then instanced, the
 * cells (discs), the hot cells' glow (dark) and the bolt segments (capsules). The
 * halo is built once per prepare(): the resting cells drawn into a texture,
 * then blurred.
 *
 * Blending is premultiplied, matching Canvas 2D: `source-over` is
 * (ONE, ONE_MINUS_SRC_ALPHA) and `lighter` is (ONE, ONE).
 *
 * The renderer owns its canvas and its context. dispose() frees every GL
 * object, releases the context (browsers cap the live contexts a page may
 * hold, and a detached canvas's context lives until garbage collection) and
 * takes the canvas out of the page.
 */

import {
  createRigCellLook,
  lookRigCell,
  rigHaloLevel,
  type RigField,
} from './rigField'
import {
  BOLT_CORE,
  BOLT_CRACK,
  BOLT_GLOW,
  boltFade,
  boltReveal,
  cellRadius,
  crackAlpha,
  crackColour,
  GLOW_GRADIENT,
  GLOW_MIN_HEAT,
  glowSpriteAlpha,
  glowSpriteSize,
  HALO_ALPHA,
  HALO_BLUR_CSS,
  HALO_PAD_CSS,
  restAlpha,
  rigCellColour,
  segmentWeight,
} from './rigLook'
import type { RigFrame, RigPalette, RigRenderer, RigScene } from './rigRenderer'
import type { RGB } from './sampleWordmark'
import { createGaussianBlur } from './webgl2GaussianBlur'
import {
  createProgram,
  createRenderTarget,
  createUnitQuad,
  deleteRenderTarget,
  deleteUnitQuad,
  type RenderTarget,
} from './webgl2Program'
import { HOT, REST_BRIGHTNESS } from './wordmarkLook'

const CONTEXT_ATTRIBUTES: WebGLContextAttributes = {
  alpha: true,
  premultipliedAlpha: true,
  antialias: false,
  depth: false,
  stencil: false,
  preserveDrawingBuffer: false,
  // Software GL spends about a second of main thread on this rig's mount
  // where Canvas 2D spends about a tenth of that: the browser refuses the
  // context instead, and Canvas 2D draws.
  failIfMajorPerformanceCaveat: true,
}

/** Floats per disc instance: x, y, radius, unused, then r, g, b (0..1) and alpha. */
const DISC_FLOATS = 8
/** Floats per segment instance: ax, ay, bx, by, r, g, b, alpha, half width. */
const SEGMENT_FLOATS = 9

/** A disc instance's attributes, as createInstances reads them. */
const DISC_ATTRIBUTES: readonly (readonly [location: number, size: number, first: number])[] = [
  [1, 4, 0],
  [2, 4, 4],
]

/** Canvas px to clip space, y down like a 2D canvas. */
const TO_CLIP = `
uniform vec2 u_resolution;
vec4 toClip(vec2 p) {
  return vec4(p.x / u_resolution.x * 2.0 - 1.0, 1.0 - p.y / u_resolution.y * 2.0, 0.0, 1.0);
}`

const DISC_VERTEX = `#version 300 es
layout(location = 0) in vec2 a_corner;
layout(location = 1) in vec4 a_disc;
layout(location = 2) in vec4 a_colour;
uniform vec2 u_offset;
${TO_CLIP}
out vec2 v_local;
out float v_radius;
out vec4 v_colour;
void main() {
  // One px past the radius for the antialiased edge.
  vec2 local = a_corner * (a_disc.z + 1.0);
  v_local = local;
  v_radius = a_disc.z;
  v_colour = a_colour;
  gl_Position = toClip(a_disc.xy + u_offset + local);
}`

/** A filled circle, antialiased over one px as a canvas `arc` fill is. */
const DISC_FRAGMENT = `#version 300 es
precision highp float;
in vec2 v_local;
in float v_radius;
in vec4 v_colour;
out vec4 outColour;
void main() {
  float cover = clamp(v_radius - length(v_local) + 0.5, 0.0, 1.0);
  float alpha = v_colour.a * cover;
  outColour = vec4(v_colour.rgb * alpha, alpha);
}`

/** The glow sprite: GLOW_GRADIENT interpolated without premultiplying, as a
 *  canvas gradient is, then premultiplied and scaled by the instance alpha. */
const GLOW_FRAGMENT = `#version 300 es
precision highp float;
uniform vec4 u_stops[3];
uniform vec3 u_stopColours[3];
in vec2 v_local;
in float v_radius;
in vec4 v_colour;
out vec4 outColour;
void main() {
  float t = length(v_local) / v_radius;
  if (t >= 1.0) discard;
  vec4 c;
  if (t < u_stops[1].x) {
    float k = t / u_stops[1].x;
    c = mix(vec4(u_stopColours[0], u_stops[0].y), vec4(u_stopColours[1], u_stops[1].y), k);
  } else {
    float k = (t - u_stops[1].x) / (u_stops[2].x - u_stops[1].x);
    c = mix(vec4(u_stopColours[1], u_stops[1].y), vec4(u_stopColours[2], u_stops[2].y), k);
  }
  float alpha = c.a * v_colour.a;
  outColour = vec4(c.rgb * alpha, alpha);
}`

const SEGMENT_VERTEX = `#version 300 es
layout(location = 0) in vec2 a_corner;
layout(location = 1) in vec4 a_segment;
layout(location = 2) in vec4 a_colour;
layout(location = 3) in float a_half;
uniform vec2 u_offset;
${TO_CLIP}
out vec2 v_point;
flat out vec4 v_segment;
flat out float v_half;
out vec4 v_colour;
void main() {
  vec2 a = a_segment.xy;
  vec2 b = a_segment.zw;
  vec2 along = b - a;
  float len = length(along);
  vec2 t = len > 0.0 ? along / len : vec2(1.0, 0.0);
  vec2 n = vec2(-t.y, t.x);
  // The capsule's box, one px past the half width for the antialiased edge.
  float reach = a_half + 1.0;
  vec2 p = mix(a - t * reach, b + t * reach, a_corner.x * 0.5 + 0.5) + n * (a_corner.y * reach);
  v_point = p;
  v_segment = a_segment;
  v_half = a_half;
  v_colour = a_colour;
  gl_Position = toClip(p + u_offset);
}`

/** A stroked segment with round caps, as a canvas `stroke` of one segment. */
const SEGMENT_FRAGMENT = `#version 300 es
precision highp float;
in vec2 v_point;
flat in vec4 v_segment;
flat in float v_half;
in vec4 v_colour;
out vec4 outColour;
void main() {
  vec2 a = v_segment.xy;
  vec2 ab = v_segment.zw - a;
  float l2 = max(dot(ab, ab), 1e-6);
  float h = clamp(dot(v_point - a, ab) / l2, 0.0, 1.0);
  float d = length(v_point - a - ab * h);
  float cover = clamp(v_half - d + 0.5, 0.0, 1.0);
  float alpha = v_colour.a * cover;
  outColour = vec4(v_colour.rgb * alpha, alpha);
}`

const TEXTURE_VERTEX = `#version 300 es
layout(location = 0) in vec2 a_corner;
uniform vec4 u_rect;
${TO_CLIP}
out vec2 v_uv;
void main() {
  vec2 f = a_corner * 0.5 + 0.5;
  // Targets are drawn y down, so their rows run bottom to top.
  v_uv = vec2(f.x, 1.0 - f.y);
  gl_Position = toClip(u_rect.xy + f * u_rect.zw);
}`

const TEXTURE_FRAGMENT = `#version 300 es
precision highp float;
uniform sampler2D u_texture;
uniform float u_alpha;
in vec2 v_uv;
out vec4 outColour;
void main() {
  outColour = texture(u_texture, v_uv) * u_alpha;
}`

/**
 * The WebGL2 drawing layer on a canvas of its own, or null where WebGL2
 * cannot run here (no WebGL2, context creation refused, a shader that fails).
 * A failure other than no WebGL2 is logged outside production, so a broken
 * shader does not pass for a browser without WebGL2.
 * `onContextLost` is called if the context is lost later; the renderer then
 * draws nothing, and the caller replaces it.
 */
export function createWebGL2RigRenderer(onContextLost: () => void): RigRenderer | null {
  const canvas = document.createElement('canvas')
  canvas.width = 0
  canvas.height = 0
  canvas.setAttribute('aria-hidden', 'true')
  canvas.style.cssText = 'position:absolute;pointer-events:none;max-width:none'
  let gl: WebGL2RenderingContext | null = null
  try {
    gl = canvas.getContext('webgl2', CONTEXT_ATTRIBUTES)
    if (!gl) return null
    return buildRenderer(gl, canvas, onContextLost)
  } catch (error) {
    if (process.env.NODE_ENV !== 'production') console.error(error)
    releaseContext(gl)
    return null
  }
}

function releaseContext(gl: WebGL2RenderingContext | null): void {
  try {
    // A context the browser already took back (WebKit evicts the oldest past
    // its limit) logs INVALID_OPERATION if asked to lose it again.
    if (gl && !gl.isContextLost()) gl.getExtension('WEBGL_lose_context')?.loseContext()
  } catch {
    // Already lost or not a real context: nothing to release.
  }
}

function buildRenderer(
  gl: WebGL2RenderingContext,
  canvas: HTMLCanvasElement,
  onContextLost: () => void,
): RigRenderer {
  const discProgram = createProgram(gl, DISC_VERTEX, DISC_FRAGMENT)
  const glowProgram = createProgram(gl, DISC_VERTEX, GLOW_FRAGMENT)
  const segmentProgram = createProgram(gl, SEGMENT_VERTEX, SEGMENT_FRAGMENT)
  const textureProgram = createProgram(gl, TEXTURE_VERTEX, TEXTURE_FRAGMENT)
  const blur = createGaussianBlur(gl)

  const quad = createUnitQuad(gl)
  const maxTextureSize = gl.getParameter(gl.MAX_TEXTURE_SIZE) as number

  const discs = createInstances(gl, quad.buffer, DISC_FLOATS, DISC_ATTRIBUTES)
  const glows = createInstances(gl, quad.buffer, DISC_FLOATS, DISC_ATTRIBUTES)
  const segments = createInstances(gl, quad.buffer, SEGMENT_FLOATS, [
    [1, 4, 0],
    [2, 4, 4],
    [3, 1, 8],
  ])

  const locate = (program: WebGLProgram) => (name: string) => gl.getUniformLocation(program, name)
  const disc = locate(discProgram)
  const glow = locate(glowProgram)
  const segment = locate(segmentProgram)
  const texture = locate(textureProgram)
  const uniforms = {
    disc: { resolution: disc('u_resolution'), offset: disc('u_offset') },
    glow: {
      resolution: glow('u_resolution'),
      offset: glow('u_offset'),
      stops: glow('u_stops'),
      stopColours: glow('u_stopColours'),
    },
    segment: { resolution: segment('u_resolution'), offset: segment('u_offset') },
    texture: {
      resolution: texture('u_resolution'),
      rect: texture('u_rect'),
      alpha: texture('u_alpha'),
      texture: texture('u_texture'),
    },
  }

  let scene: RigScene | null = null
  let halo: { target: RenderTarget; pad: number } | null = null
  let lost = false
  let disposed = false

  const onLost = () => {
    lost = true
    if (!disposed) onContextLost()
  }
  canvas.addEventListener('webglcontextlost', onLost)

  const look = createRigCellLook()
  const colour: RGB = [0, 0, 0]

  /** The resting cells, drawn into a target `pad` px larger than the box on
   *  every side and blurred: the halo the frame draws under the cells. */
  const buildHalo = ({ field, dpr, baseDot, palette }: RigScene) => {
    if (!palette.isDark || field.cells.length === 0) return null
    const pad = Math.round(HALO_PAD_CSS * dpr)
    const width = field.width + pad * 2
    const height = field.height + pad * 2
    if (width > maxTextureSize || height > maxTextureSize) return null
    const target = createRenderTarget(gl, width, height)
    const scratch = createRenderTarget(gl, width, height)
    const data = discs.reserve(field.cells.length)
    const [r, g, b] = palette.foreground
    const radius = cellRadius(baseDot, REST_BRIGHTNESS, 0)
    const alpha = restAlpha(true, REST_BRIGHTNESS)
    let i = 0
    for (const c of field.cells) {
      writeDisc(data, i++, c.hx, c.hy, radius, r, g, b, alpha)
    }
    gl.bindFramebuffer(gl.FRAMEBUFFER, target.framebuffer)
    gl.viewport(0, 0, width, height)
    gl.clearColor(0, 0, 0, 0)
    gl.clear(gl.COLOR_BUFFER_BIT)
    gl.enable(gl.BLEND)
    gl.blendFunc(gl.ONE, gl.ONE_MINUS_SRC_ALPHA)
    gl.useProgram(discProgram)
    gl.uniform2f(uniforms.disc.resolution, width, height)
    gl.uniform2f(uniforms.disc.offset, pad, pad)
    discs.draw(i)
    blur.blur(target, scratch, Math.round(HALO_BLUR_CSS * dpr))
    deleteRenderTarget(gl, scratch)
    return { target, pad }
  }

  const setGlowColours = (palette: RigPalette) => {
    const stops = new Float32Array(GLOW_GRADIENT.length * 4)
    const colours = new Float32Array(GLOW_GRADIENT.length * 3)
    GLOW_GRADIENT.forEach(([stop, name, alpha], index) => {
      const rgb = name === 'hot' ? HOT : palette.primary
      stops[index * 4] = stop
      stops[index * 4 + 1] = alpha
      colours.set([rgb[0] / 255, rgb[1] / 255, rgb[2] / 255], index * 3)
    })
    gl.useProgram(glowProgram)
    gl.uniform4fv(uniforms.glow.stops, stops)
    gl.uniform3fv(uniforms.glow.stopColours, colours)
  }

  const drawFrame = ({ field, dpr, baseDot, palette }: RigScene, frame: RigFrame) => {
    const width = canvas.width
    const height = canvas.height
    gl.bindFramebuffer(gl.FRAMEBUFFER, null)
    gl.viewport(0, 0, width, height)
    gl.clearColor(0, 0, 0, 0)
    gl.clear(gl.COLOR_BUFFER_BIT)
    gl.enable(gl.BLEND)
    const { offsetX, offsetY, tuning, still, glowLevel } = frame

    const haloAlpha = HALO_ALPHA * rigHaloLevel(field, still) * glowLevel
    if (halo && haloAlpha > 0) {
      const { target, pad } = halo
      gl.blendFunc(gl.ONE, gl.ONE)
      gl.useProgram(textureProgram)
      gl.uniform2f(uniforms.texture.resolution, width, height)
      gl.uniform4f(uniforms.texture.rect, offsetX - pad, offsetY - pad, target.width, target.height)
      gl.uniform1f(uniforms.texture.alpha, haloAlpha)
      gl.activeTexture(gl.TEXTURE0)
      gl.bindTexture(gl.TEXTURE_2D, target.texture)
      gl.uniform1i(uniforms.texture.texture, 0)
      gl.bindVertexArray(quad.vao)
      gl.drawArrays(gl.TRIANGLE_STRIP, 0, 4)
      gl.bindTexture(gl.TEXTURE_2D, null)
    }

    const cellData = discs.reserve(field.cells.length)
    const glowData = palette.isDark ? glows.reserve(field.cells.length) : null
    let cellCount = 0
    let glowCount = 0
    for (const cell of field.cells) {
      lookRigCell(field, cell, tuning, still, look)
      if (look.opacity < 0.01) continue
      const heat = look.heat
      rigCellColour(palette, heat, colour)
      writeDisc(
        cellData,
        cellCount++,
        look.x,
        look.y,
        cellRadius(baseDot, look.size, heat),
        Math.round(colour[0]),
        Math.round(colour[1]),
        Math.round(colour[2]),
        restAlpha(palette.isDark, look.brightness) * look.opacity,
      )
      if (glowData && heat > GLOW_MIN_HEAT) {
        const strength = heat * look.opacity
        writeDisc(
          glowData,
          glowCount++,
          look.x,
          look.y,
          glowSpriteSize(strength, dpr) / 2,
          0,
          0,
          0,
          glowSpriteAlpha(strength),
        )
      }
    }
    gl.blendFunc(gl.ONE, gl.ONE_MINUS_SRC_ALPHA)
    gl.useProgram(discProgram)
    gl.uniform2f(uniforms.disc.resolution, width, height)
    gl.uniform2f(uniforms.disc.offset, offsetX, offsetY)
    discs.draw(cellCount)

    if (glowCount > 0) {
      gl.blendFunc(gl.ONE, gl.ONE)
      gl.useProgram(glowProgram)
      gl.uniform2f(uniforms.glow.resolution, width, height)
      gl.uniform2f(uniforms.glow.offset, offsetX, offsetY)
      glows.draw(glowCount)
    }

    if (!still && field.bolts.length > 0) {
      const count = writeBolts(field, dpr, palette)
      if (count > 0) {
        if (palette.isDark) gl.blendFunc(gl.ONE, gl.ONE)
        else gl.blendFunc(gl.ONE, gl.ONE_MINUS_SRC_ALPHA)
        gl.useProgram(segmentProgram)
        gl.uniform2f(uniforms.segment.resolution, width, height)
        gl.uniform2f(uniforms.segment.offset, offsetX, offsetY)
        segments.draw(count)
      }
    }
    gl.bindVertexArray(null)
  }

  /** Writes the bolts' visible segments as stroke instances, in the order
   *  rigRender.ts strokes them. Returns the instance count. */
  const writeBolts = (field: RigField, dpr: number, palette: RigPalette): number => {
    const { primary, isDark } = palette
    const crack = crackColour(palette)
    let count = 0
    for (const bolt of field.bolts) {
      const fade = boltFade(bolt, field.time)
      if (fade <= 0) continue
      const reveal = boltReveal(bolt, field.time)
      const data = segments.reserve(count + bolt.segments.length * 2)
      for (const s of bolt.segments) {
        if (Math.hypot(s.ax - bolt.originX, s.ay - bolt.originY) > reveal) continue
        const weight = segmentWeight(s.gen)
        const alpha = fade * weight
        if (alpha <= 0.01) continue
        const main = s.gen === 0 ? 0 : 1
        if (isDark) {
          writeSegment(data, count++, s, primary, BOLT_GLOW.alpha * alpha, (dpr * BOLT_GLOW.width[main]) / 2)
          writeSegment(data, count++, s, BOLT_CORE.colour, BOLT_CORE.alpha * alpha, (dpr * BOLT_CORE.width[main]) / 2)
        } else {
          writeSegment(data, count++, s, crack, crackAlpha(weight) * alpha, (dpr * BOLT_CRACK.width[main]) / 2)
        }
      }
    }
    return count
  }

  const freeHalo = () => {
    deleteRenderTarget(gl, halo?.target ?? null)
    halo = null
  }

  return {
    kind: 'webgl2',
    canvas,
    prepare(next) {
      scene = next
      if (lost || disposed) return
      freeHalo()
      halo = buildHalo(next)
      setGlowColours(next.palette)
    },
    draw(frame) {
      if (!scene || lost || disposed || gl.isContextLost()) return
      if (canvas.width === 0 || canvas.height === 0) return
      drawFrame(scene, frame)
    },
    dispose() {
      if (disposed) return
      disposed = true
      canvas.removeEventListener('webglcontextlost', onLost)
      if (!gl.isContextLost()) {
        freeHalo()
        blur.dispose()
        for (const instances of [discs, glows, segments]) instances.dispose()
        deleteUnitQuad(gl, quad)
        for (const program of [discProgram, glowProgram, segmentProgram, textureProgram]) {
          gl.deleteProgram(program)
        }
      }
      releaseContext(gl)
      scene = null
      canvas.remove()
    },
  }
}

function writeDisc(
  data: Float32Array,
  index: number,
  x: number,
  y: number,
  radius: number,
  r: number,
  g: number,
  b: number,
  alpha: number,
): void {
  const o = index * DISC_FLOATS
  data[o] = x
  data[o + 1] = y
  data[o + 2] = radius
  data[o + 3] = 0
  data[o + 4] = r / 255
  data[o + 5] = g / 255
  data[o + 6] = b / 255
  data[o + 7] = alpha
}

function writeSegment(
  data: Float32Array,
  index: number,
  s: { ax: number; ay: number; bx: number; by: number },
  rgb: RGB,
  alpha: number,
  half: number,
): void {
  const o = index * SEGMENT_FLOATS
  data[o] = s.ax
  data[o + 1] = s.ay
  data[o + 2] = s.bx
  data[o + 3] = s.by
  data[o + 4] = rgb[0] / 255
  data[o + 5] = rgb[1] / 255
  data[o + 6] = rgb[2] / 255
  data[o + 7] = alpha
  data[o + 8] = half
}

/**
 * One instanced draw of the unit quad: a vertex array whose attribute 0 is
 * the quad's corner and whose others step once per instance through a buffer
 * of `floats` floats per instance. `attributes` lists [location, size, first
 * float] for each. The CPU-side array grows to the largest count reserved.
 */
function createInstances(
  gl: WebGL2RenderingContext,
  quad: WebGLBuffer,
  floats: number,
  attributes: readonly (readonly [location: number, size: number, first: number])[],
) {
  const buffer = gl.createBuffer()
  const vao = gl.createVertexArray()
  let data = new Float32Array(0)
  let capacity = 0
  gl.bindVertexArray(vao)
  gl.bindBuffer(gl.ARRAY_BUFFER, quad)
  gl.enableVertexAttribArray(0)
  gl.vertexAttribPointer(0, 2, gl.FLOAT, false, 0, 0)
  gl.bindBuffer(gl.ARRAY_BUFFER, buffer)
  for (const [location, size, first] of attributes) {
    gl.enableVertexAttribArray(location)
    gl.vertexAttribPointer(location, size, gl.FLOAT, false, floats * 4, first * 4)
    gl.vertexAttribDivisor(location, 1)
  }
  gl.bindVertexArray(null)
  gl.bindBuffer(gl.ARRAY_BUFFER, null)
  return {
    /** The CPU-side array, with room for at least `count` instances; earlier
     *  instances are kept. */
    reserve(count: number): Float32Array {
      if (count > capacity) {
        capacity = Math.max(count, capacity * 2, 64)
        const grown = new Float32Array(capacity * floats)
        grown.set(data)
        data = grown
        gl.bindBuffer(gl.ARRAY_BUFFER, buffer)
        gl.bufferData(gl.ARRAY_BUFFER, data.byteLength, gl.DYNAMIC_DRAW)
        gl.bindBuffer(gl.ARRAY_BUFFER, null)
      }
      return data
    },
    /** Uploads the first `count` instances and draws them with the program
     *  in use. */
    draw(count: number) {
      if (count === 0) return
      gl.bindBuffer(gl.ARRAY_BUFFER, buffer)
      gl.bufferSubData(gl.ARRAY_BUFFER, 0, data, 0, count * floats)
      gl.bindBuffer(gl.ARRAY_BUFFER, null)
      gl.bindVertexArray(vao)
      gl.drawArraysInstanced(gl.TRIANGLE_STRIP, 0, 4, count)
    },
    dispose() {
      gl.deleteBuffer(buffer)
      gl.deleteVertexArray(vao)
    },
  }
}
