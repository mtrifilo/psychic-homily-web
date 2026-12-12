import { readdirSync, readFileSync } from 'node:fs'
import { join, relative, resolve } from 'node:path'
import { describe, expect, it } from 'vitest'

/**
 * The driver is a tool, not part of the product. Nothing outside this folder
 * may import it: an import from app code would pull Playwright toward the
 * bundle and let the tool's secrets handling be reached from a page.
 */
const FRONTEND = resolve(__dirname, '..')
const SKIP = new Set(['node_modules', '.next', 'stage-verify', 'public', 'coverage', 'test-results', 'playwright-report'])
const IMPORT = /(?:from\s+|import\s*\(\s*|require\s*\(\s*)['"][^'"]*stage-verify[^'"]*['"]/

function* sources(dir: string): Generator<string> {
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    if (entry.isDirectory()) {
      if (!SKIP.has(entry.name) && !entry.name.startsWith('.')) yield* sources(join(dir, entry.name))
    } else if (/\.(m|c)?[jt]sx?$/.test(entry.name)) {
      yield join(dir, entry.name)
    }
  }
}

describe('stage-verify import boundary', () => {
  it('no frontend module outside stage-verify imports it', () => {
    const offenders = [...sources(FRONTEND)].filter(file => IMPORT.test(readFileSync(file, 'utf8'))).map(f => relative(FRONTEND, f))
    expect(offenders).toEqual([])
  })

  it('the pattern catches the import forms it guards', () => {
    expect(IMPORT.test("import { main } from '@/stage-verify/commands'")).toBe(true)
    expect(IMPORT.test("const m = await import('../stage-verify/runner')")).toBe(true)
    expect(IMPORT.test("import { x } from '@/lib/stage'")).toBe(false)
  })
})
