import { describe, expect, it } from 'vitest'
import { nextPageCount, nextPageOffset, pluralize, uniqueBy, uniqueById } from './pagedList'

describe('uniqueById', () => {
  it('keeps page order and drops a row repeated on a later page', () => {
    const rows = uniqueById([
      [{ id: 1 }, { id: 2 }],
      [{ id: 2 }, { id: 3 }],
    ])
    expect(rows.map(row => row.id)).toEqual([1, 2, 3])
  })

  it('drops rows already shown elsewhere', () => {
    const rows = uniqueById([[{ id: 1 }, { id: 4 }]], new Set([1]))
    expect(rows.map(row => row.id)).toEqual([4])
  })

  it('tolerates a null page', () => {
    expect(uniqueById([null, [{ id: 7 }]]).map(row => row.id)).toEqual([7])
  })
})

describe('pluralize', () => {
  it('uses the singular for one and groups thousands', () => {
    expect(pluralize(1, 'show', 'shows')).toBe('1 show')
    expect(pluralize(1200, 'show', 'shows')).toBe('1,200 shows')
  })
})

describe('nextPageCount', () => {
  it('counts what the server has left past the pages asked for, at most a page', () => {
    expect(nextPageCount(1, 230)).toBe(100)
    expect(nextPageCount(2, 230)).toBe(30)
    expect(nextPageCount(3, 230)).toBe(0)
  })
})

describe('uniqueBy', () => {
  it('drops a repeat by the given key', () => {
    const rows = uniqueBy([[{ show_id: 1 }], [{ show_id: 1 }, { show_id: 2 }]], row => row.show_id)
    expect(rows.map(row => row.show_id)).toEqual([1, 2])
  })
})

describe('nextPageOffset', () => {
  it('moves on by a page while rows are left, and stops exactly at the end', () => {
    expect(nextPageOffset(0, 101)).toBe(100)
    expect(nextPageOffset(0, 100)).toBeUndefined()
    expect(nextPageOffset(100, 143)).toBeUndefined()
  })
})
