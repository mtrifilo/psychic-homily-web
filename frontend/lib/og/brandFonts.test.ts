import { describe, it, expect, vi, beforeEach } from 'vitest'
import { readFileSync } from 'node:fs'
import { join } from 'node:path'

const { readFile } = vi.hoisted(() => ({ readFile: vi.fn<(path: string) => Promise<Buffer>>() }))
vi.mock('node:fs/promises', async importOriginal => {
  const actual = await importOriginal<typeof import('node:fs/promises')>()
  const mocked = { ...actual, readFile: (path: string) => readFile(path) }
  return { ...mocked, default: mocked }
})

vi.mock('@sentry/nextjs', () => ({ captureException: vi.fn() }))

const FONT_DIR = join(process.cwd(), 'lib/og/fonts')
const realRead = (path: string) => Promise.resolve(readFileSync(path))
const missing = (path: string) =>
  Promise.reject(Object.assign(new Error(`ENOENT: ${path}`), { code: 'ENOENT' }))

async function load() {
  vi.resetModules()
  return import('./brandFonts')
}

beforeEach(() => {
  readFile.mockReset()
})

describe('loadBrandFonts', () => {
  it('reads the four shipped faces from the app root', async () => {
    readFile.mockImplementation(realRead)
    const { loadBrandFonts } = await load()
    const { fonts, fallbackMissing } = await loadBrandFonts()

    expect(fallbackMissing).toBe(false)
    expect(fonts.map(f => [f.name, f.weight])).toEqual([
      ['Schibsted Grotesk', 700],
      ['Schibsted Grotesk', 400],
      ['Golos Text', 400],
      ['PH Fallback', 400],
    ])
    expect(readFile.mock.calls.map(([path]) => path).sort()).toEqual(
      [
        'GolosText-Regular.ttf',
        'NotoSans-Regular.ttf',
        'SchibstedGrotesk-Bold.ttf',
        'SchibstedGrotesk-Regular.ttf',
      ].map(file => join(FONT_DIR, file))
    )
  })

  it('hands Satori exactly the file bytes, not a view into a pooled buffer', async () => {
    readFile.mockImplementation(realRead)
    const { loadBrandFonts } = await load()
    const { fonts } = await loadBrandFonts()
    const onDisk = readFileSync(join(FONT_DIR, 'SchibstedGrotesk-Bold.ttf'))

    expect(fonts[0].data.byteLength).toBe(onDisk.byteLength)
    expect(Buffer.from(fonts[0].data).equals(onDisk)).toBe(true)
  })

  it('returns the same array to every caller, so Satori can memoize on it', async () => {
    readFile.mockImplementation(realRead)
    const { loadBrandFonts } = await load()
    const first = await loadBrandFonts()
    const second = await loadBrandFonts()

    expect(second.fonts).toBe(first.fonts)
    expect(readFile).toHaveBeenCalledTimes(4)
  })

  it('rejects when a brand face is missing from the deployment', async () => {
    readFile.mockImplementation(path =>
      path.endsWith('GolosText-Regular.ttf') ? missing(path) : realRead(path)
    )
    const { loadBrandFonts } = await load()

    await expect(loadBrandFonts()).rejects.toThrow(/ENOENT/)
  })

  it('rejects a brand face whose bytes are not a font', async () => {
    readFile.mockImplementation(path =>
      path.endsWith('SchibstedGrotesk-Regular.ttf')
        ? Promise.resolve(Buffer.from('<html>not a font</html>'))
        : realRead(path)
    )
    const { loadBrandFonts } = await load()

    await expect(loadBrandFonts()).rejects.toThrow(
      'OG font asset SchibstedGrotesk-Regular.ttf is not a font'
    )
  })

  it('rejects an empty file rather than reading past its end', async () => {
    readFile.mockImplementation(path =>
      path.endsWith('SchibstedGrotesk-Bold.ttf') ? Promise.resolve(Buffer.alloc(0)) : realRead(path)
    )
    const { loadBrandFonts } = await load()

    await expect(loadBrandFonts()).rejects.toThrow('is not a font')
  })

  it('does not pin a failed load, so a later request can recover', async () => {
    readFile.mockImplementation(missing)
    const { loadBrandFonts } = await load()
    await expect(loadBrandFonts()).rejects.toThrow()

    readFile.mockImplementation(realRead)
    const { fonts } = await loadBrandFonts()
    expect(fonts).toHaveLength(4)
  })

  it('keeps the brand faces and reports the gap when only the fallback is missing', async () => {
    readFile.mockImplementation(path =>
      path.endsWith('NotoSans-Regular.ttf') ? missing(path) : realRead(path)
    )
    const { loadBrandFonts } = await load()
    const { fonts, fallbackMissing } = await loadBrandFonts()

    expect(fallbackMissing).toBe(true)
    expect(fonts.map(f => f.name)).toEqual([
      'Schibsted Grotesk',
      'Schibsted Grotesk',
      'Golos Text',
    ])
  })
})

describe('loadBrandFontsOrDefault', () => {
  it('degrades to the default face instead of throwing when a brand face is missing', async () => {
    readFile.mockImplementation(missing)
    vi.resetModules()
    const { loadBrandFontsOrDefault } = await import('./response')

    await expect(loadBrandFontsOrDefault()).resolves.toEqual({ fonts: undefined, degraded: true })
  })

  it('is not degraded when the brand faces load', async () => {
    readFile.mockImplementation(realRead)
    vi.resetModules()
    const { loadBrandFontsOrDefault } = await import('./response')
    const result = await loadBrandFontsOrDefault()

    expect(result.degraded).toBe(false)
    expect(result.fonts).toHaveLength(4)
  })
})
