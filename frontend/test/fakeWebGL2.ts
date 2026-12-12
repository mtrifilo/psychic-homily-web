/**
 * A stand-in WebGL2 context for jsdom, which has none. It draws nothing; it
 * records what a renderer allocates and frees, its draw calls, the uniforms it
 * looks up and the floats it sets, and whether the context is lost, so tests
 * can check the choice of renderer, fallbacks, context loss and disposal. It
 * checks no pixels.
 *
 * Every property not listed below reads as a GL enum (a number) or a no-op
 * method, so the code under test runs unchanged.
 */

import { vi } from 'vitest'

type Kind = 'program' | 'shader' | 'buffer' | 'vertexArray' | 'texture' | 'framebuffer'

export interface FakeWebGL2 {
  context: WebGL2RenderingContext
  /** GL objects created and not yet deleted, by kind. */
  live: Record<Kind, Set<object>>
  /** True once loseContext() ran or the loss was simulated. */
  readonly lost: boolean
  loseContext: ReturnType<typeof vi.fn>
  drawArraysInstanced: ReturnType<typeof vi.fn>
  /** Uniform names looked up on a program whose attached shaders do not
   *  declare them: a real context returns null for them, and setting one
   *  does nothing. */
  undeclaredUniforms: Set<string>
  /** Every `uniform1f` value set, by uniform name, in order. */
  floatUniforms: Map<string, number[]>
  /** Loses the context as a browser does: the canvas gets `webglcontextlost`. */
  simulateLoss(): void
}

/** Contexts made by createFakeWebGL2 that are not lost: browsers cap these. */
export const liveFakeContexts = new Set<FakeWebGL2>()

export function createFakeWebGL2(
  canvas: HTMLCanvasElement,
  { shadersCompile = true }: { shadersCompile?: boolean } = {},
): FakeWebGL2 {
  const live: FakeWebGL2['live'] = {
    program: new Set(),
    shader: new Set(),
    buffer: new Set(),
    vertexArray: new Set(),
    texture: new Set(),
    framebuffer: new Set(),
  }
  let lost = false
  const create = (kind: Kind) => () => {
    const object = { kind }
    if (!lost) live[kind].add(object)
    return object
  }
  const remove = (kind: Kind) => (object: object | null) => {
    if (object) live[kind].delete(object)
  }
  const lose = () => {
    if (lost) return
    lost = true
    liveFakeContexts.delete(fake)
    canvas.dispatchEvent(new Event('webglcontextlost'))
  }
  const loseContext = vi.fn(lose)
  const drawArraysInstanced = vi.fn()
  const shaderUniforms = new Map<object, string[]>()
  const programUniforms = new Map<object, Set<string>>()
  const undeclaredUniforms = new Set<string>()
  const floatUniforms = new Map<string, number[]>()
  const methods: Record<string, unknown> = {
    canvas,
    createProgram: create('program'),
    createShader: create('shader'),
    createBuffer: create('buffer'),
    createVertexArray: create('vertexArray'),
    createTexture: create('texture'),
    createFramebuffer: create('framebuffer'),
    deleteProgram: remove('program'),
    deleteShader: remove('shader'),
    deleteBuffer: remove('buffer'),
    deleteVertexArray: remove('vertexArray'),
    deleteTexture: remove('texture'),
    deleteFramebuffer: remove('framebuffer'),
    getShaderParameter: () => shadersCompile,
    getProgramParameter: () => shadersCompile,
    getShaderInfoLog: () => 'fake compile error',
    getProgramInfoLog: () => 'fake link error',
    shaderSource: (shader: object, source: string) => {
      shaderUniforms.set(shader, [...source.matchAll(/uniform\s+\w+\s+(\w+)/g)].map(match => match[1]))
    },
    attachShader: (program: object, shader: object) => {
      const names = programUniforms.get(program) ?? new Set<string>()
      for (const name of shaderUniforms.get(shader) ?? []) names.add(name)
      programUniforms.set(program, names)
    },
    getUniformLocation: (program: object, name: string) => {
      if (programUniforms.get(program)?.has(name)) return { name }
      undeclaredUniforms.add(name)
      return null
    },
    uniform1f: (location: { name: string } | null, value: number) => {
      if (!location) return
      const values = floatUniforms.get(location.name) ?? []
      values.push(value)
      floatUniforms.set(location.name, values)
    },
    getParameter: () => 4096,
    isContextLost: () => lost,
    getExtension: (name: string) => (name === 'WEBGL_lose_context' ? { loseContext } : null),
    drawArraysInstanced,
  }
  let enumValue = 0x1000
  const enums = new Map<string, number>()
  const context = new Proxy(methods, {
    get(target, property) {
      if (typeof property !== 'string') return undefined
      if (property in target) return target[property]
      if (/^[A-Z0-9_]+$/.test(property)) {
        if (!enums.has(property)) enums.set(property, enumValue++)
        return enums.get(property)
      }
      return () => undefined
    },
  }) as unknown as WebGL2RenderingContext

  const fake: FakeWebGL2 = {
    context,
    live,
    get lost() {
      return lost
    },
    loseContext,
    drawArraysInstanced,
    undeclaredUniforms,
    floatUniforms,
    simulateLoss: lose,
  }
  liveFakeContexts.add(fake)
  return fake
}

/** Live GL objects across every kind. */
export function liveGLObjects(fake: FakeWebGL2): number {
  return Object.values(fake.live).reduce((sum, set) => sum + set.size, 0)
}
