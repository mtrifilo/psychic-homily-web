import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { ALL_SHARD_IDS, shardRoutePath } from '@/app/sitemap-shards'
import { readNotFoundPrerender } from './not-found-prerender/read'
import { hasContent, prerenderedFiles } from './prerendered-file'
import { findShardsWithoutFallback, shardBodyPaths } from './sitemap-prerender/check'

/**
 * Both build checks against real folders. A check that accepts either of two
 * places must still refuse a build that has the files in neither.
 */
let buildDir: string
beforeEach(() => {
  buildDir = mkdtempSync(join(tmpdir(), 'prerendered-'))
})
afterEach(() => {
  rmSync(buildDir, { recursive: true, force: true })
})

function write(file: string, content: string) {
  mkdirSync(dirname(join(buildDir, file)), { recursive: true })
  writeFileSync(join(buildDir, file), content)
}

const NOT_FOUND = prerenderedFiles('/_not-found', 'APP_PAGE', '/_not-found/page')
const PLACES = [
  ['a plain build', 0],
  ['a build with a platform adapter', 1],
] as const

const manifest = {
  routes: Object.fromEntries(ALL_SHARD_IDS.map(id => [shardRoutePath(id), { renderingMode: 'STATIC' }])),
}
const failingShards = () =>
  findShardsWithoutFallback(manifest, file => hasContent(buildDir, file)).length

describe('the sitemap check', () => {
  it.each(PLACES)('passes on the files of %s', (_build, place) => {
    for (const id of ALL_SHARD_IDS) write(shardBodyPaths(id)[place], '<urlset/>')
    expect(failingShards()).toBe(0)
  })

  it('refuses every shard when neither place exists', () => {
    expect(failingShards()).toBe(ALL_SHARD_IDS.length)
  })

  it('refuses every shard when both folders exist and are empty', () => {
    for (const id of ALL_SHARD_IDS) {
      for (const file of shardBodyPaths(id)) mkdirSync(dirname(join(buildDir, file)), { recursive: true })
    }
    expect(failingShards()).toBe(ALL_SHARD_IDS.length)
  })

  it('refuses every shard when the files are there and empty', () => {
    for (const id of ALL_SHARD_IDS) for (const file of shardBodyPaths(id)) write(file, '')
    expect(failingShards()).toBe(ALL_SHARD_IDS.length)
  })
})

describe('the not-found check', () => {
  it.each(PLACES)('reads the page of %s', (_build, place) => {
    write(`${NOT_FOUND[place]}.meta`, '{"status":404}')
    write(`${NOT_FOUND[place]}.html`, '<main>')
    expect(readNotFoundPrerender(buildDir)).toEqual({ meta: { status: 404 }, html: '<main>' })
  })

  it('refuses a build where neither place exists', () => {
    expect(() => readNotFoundPrerender(buildDir)).toThrow('no prerendered /_not-found')
  })

  it('refuses a build where both folders exist and are empty', () => {
    for (const file of NOT_FOUND) mkdirSync(dirname(join(buildDir, file)), { recursive: true })
    expect(() => readNotFoundPrerender(buildDir)).toThrow('no prerendered /_not-found')
  })

  it('refuses a page whose two halves are in different places', () => {
    write(`${NOT_FOUND[0]}.meta`, '{}')
    write(`${NOT_FOUND[1]}.html`, '<main>')
    expect(() => readNotFoundPrerender(buildDir)).toThrow('no prerendered /_not-found')
  })
})
