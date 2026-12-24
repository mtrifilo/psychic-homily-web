import { describe, expect, it } from 'vitest'
import { findExactTag } from './exactTagMatch'
import type { TagListItem } from './types'

function tag(id: number, name: string, matched_via_alias?: string): TagListItem {
  return {
    id,
    name,
    slug: `tag-${id}`,
    category: 'genre',
    is_official: false,
    usage_count: 1,
    created_at: '',
    matched_via_alias,
  }
}

describe('findExactTag', () => {
  it.each([
    ['Post Punk', 'post-punk'],
    ['postpunk', 'post-punk'],
    [' post\u2013punk ', 'post-punk'],
    ['rock n roll', 'rock \u2018n\u2019 roll'],
    ['DC', 'D.C.'],
    ['c++', 'C++'],
  ])('takes %j as the tag %j', (typed, name) => {
    expect(findExactTag(typed, [tag(1, name)])?.id).toBe(1)
  })

  it.each([
    ['indie', 'indie rock'],
    ['c++', 'c'],
    ['c', 'c++'],
    ['', 'punk'],
    ['--', '++'],
  ])('does not take %j as the tag %j', (typed, name) => {
    expect(findExactTag(typed, [tag(1, name)])).toBeUndefined()
  })

  it('ignores every character the server ignores', () => {
    const ignored = [
      ...' \t\r\n!"#$%&\'()*+,-./:;<=>?@[\\]^_`{|}~',
      ...'\u00a0\u2010\u2011\u2012\u2013\u2014\u2018\u2019\u201c\u201d',
    ]
    const kept = ignored.filter(
      ch => !findExactTag('postpunk', [tag(1, `post${ch}punk`)])
    )
    expect(kept).toEqual([])
    expect(findExactTag('postpunk', [tag(1, 'post\u00e9punk')])).toBeUndefined()
  })

  it('takes the alias the search credited, but not a partial one', () => {
    expect(findExactTag('hiphop', [tag(1, 'rap', 'hip hop')])?.id).toBe(1)
    expect(findExactTag('hip', [tag(1, 'rap', 'hip hop')])).toBeUndefined()
  })

  it('prefers the name as typed, then another spelling, then an alias', () => {
    const alias = tag(1, 'other', 'dc')
    const spelling = tag(2, 'D.C.')
    const asTyped = tag(3, 'dc')
    expect(findExactTag('dc', [alias, spelling, asTyped])?.id).toBe(3)
    expect(findExactTag('dc', [alias, spelling])?.id).toBe(2)
  })
})
