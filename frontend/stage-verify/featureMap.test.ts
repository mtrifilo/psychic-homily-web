import { existsSync, readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'
import { loadEntries } from './entry'
import { FEATURE_MAP_PATH, renderFeatureMap } from './featureMap'

describe('the generated feature map page', () => {
  it('is up to date with the entries (if not, run: cd frontend && bun stage-verify/cli.ts map)', () => {
    const { entries, problems } = loadEntries()
    expect(problems).toEqual([])
    expect(existsSync(FEATURE_MAP_PATH)).toBe(true)
    expect(readFileSync(FEATURE_MAP_PATH, 'utf8')).toBe(renderFeatureMap(entries))
  })

  it('has a section per area and every entry by name', () => {
    const { entries } = loadEntries()
    const page = renderFeatureMap(entries)
    for (const area of new Set(entries.map(e => e.name.split('.')[0]))) expect(page).toContain(`\n## ${area}\n`)
    for (const e of entries) expect(page).toContain(`\`${e.name}\``)
    expect(page).toContain('## Which changes are user-facing')
  })
})
