import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { renderHook, act } from '@testing-library/react'
import { useCommandPalette, openCommandPalette } from './useCommandPalette'

describe('useCommandPalette', () => {
  beforeEach(() => {
    localStorage.clear()
    vi.restoreAllMocks()
  })

  describe('open/close state', () => {
    it('should start closed', () => {
      const { result } = renderHook(() => useCommandPalette())
      expect(result.current.open).toBe(false)
    })

    it('should toggle on Cmd+K', () => {
      const { result } = renderHook(() => useCommandPalette())

      act(() => {
        document.dispatchEvent(
          new KeyboardEvent('keydown', { key: 'k', metaKey: true })
        )
      })
      expect(result.current.open).toBe(true)

      act(() => {
        document.dispatchEvent(
          new KeyboardEvent('keydown', { key: 'k', metaKey: true })
        )
      })
      expect(result.current.open).toBe(false)
    })

    it('should toggle on Ctrl+K', () => {
      const { result } = renderHook(() => useCommandPalette())

      act(() => {
        document.dispatchEvent(
          new KeyboardEvent('keydown', { key: 'k', ctrlKey: true })
        )
      })
      expect(result.current.open).toBe(true)
    })

    it('should not toggle on plain K key', () => {
      const { result } = renderHook(() => useCommandPalette())

      act(() => {
        document.dispatchEvent(
          new KeyboardEvent('keydown', { key: 'k' })
        )
      })
      expect(result.current.open).toBe(false)
    })

    it('should open via setOpen', () => {
      const { result } = renderHook(() => useCommandPalette())

      act(() => {
        result.current.setOpen(true)
      })
      expect(result.current.open).toBe(true)
    })

    it('should open via custom event', () => {
      const { result } = renderHook(() => useCommandPalette())

      act(() => {
        openCommandPalette()
      })
      expect(result.current.open).toBe(true)
    })
  })

  describe('recent searches', () => {
    const RECENTS_KEY = 'command-palette-recent-v2'
    // The key every earlier version of the app reads and rewrites as strings.
    const LABEL_ONLY_KEY = 'command-palette-recent'
    const storedUnder = (key: string): unknown =>
      JSON.parse(localStorage.getItem(key) ?? 'null')
    const storedRecents = (): unknown => storedUnder(RECENTS_KEY)

    it('should return empty array when no recent searches', () => {
      const { result } = renderHook(() => useCommandPalette())
      expect(result.current.getRecentSearches()).toEqual([])
    })

    it('should add and retrieve recent searches', () => {
      const { result } = renderHook(() => useCommandPalette())

      act(() => {
        result.current.addRecentSearch({ label: 'Shows' })
      })
      expect(result.current.getRecentSearches()).toEqual([{ label: 'Shows' }])
    })

    it('should deduplicate recent searches and move to front', () => {
      const { result } = renderHook(() => useCommandPalette())

      act(() => {
        result.current.addRecentSearch({ label: 'Shows' })
        result.current.addRecentSearch({ label: 'Artists' })
        result.current.addRecentSearch({ label: 'Shows' })
      })

      const recent = result.current.getRecentSearches()
      expect(recent).toEqual([{ label: 'Shows' }, { label: 'Artists' }])
    })

    it('drops stored entries the caller names as the same destination', () => {
      localStorage.setItem(
        RECENTS_KEY,
        JSON.stringify(['My Library', 'A', 'B', 'C', 'D'].map(label => ({ label })))
      )
      const { result } = renderHook(() => useCommandPalette())

      act(() => {
        result.current.addRecentSearch(
          { label: 'Library' },
          stored => stored.label === 'My Library'
        )
      })

      expect(result.current.getRecentSearches()).toEqual(
        ['Library', 'A', 'B', 'C', 'D'].map(label => ({ label }))
      )
    })

    describe.each([
      ['the current key', RECENTS_KEY],
      ['the label-only key', LABEL_ONLY_KEY],
    ])('under %s', (_which, key) => {
      it.each([
        ['{}'],
        ['5'],
        ['true'],
        ['[null, "Shows", 3, "  ", ["Shows"]]'],
        ['not-valid-json'],
      ])('reads stored %s as only its usable entries', stored => {
        localStorage.setItem(key, stored)
        const { result } = renderHook(() => useCommandPalette())
        const expected = stored.startsWith('[') ? [{ label: 'Shows' }] : []
        expect(result.current.getRecentSearches()).toEqual(expected)
      })

      it('replaces text it cannot read at the next save', () => {
        localStorage.setItem(key, 'not-valid-json')
        const { result } = renderHook(() => useCommandPalette())

        act(() => {
          result.current.addRecentSearch({ label: 'Shows' })
        })

        expect(result.current.getRecentSearches()).toEqual([{ label: 'Shows' }])
      })
    })

    describe('recents saved before paths were stored', () => {
      const labelOnly = ['Emma Ruth Rundle', 'Shows']

      it('are read while nothing has been saved since', () => {
        localStorage.setItem(LABEL_ONLY_KEY, JSON.stringify(labelOnly))
        const { result } = renderHook(() => useCommandPalette())

        expect(result.current.getRecentSearches()).toEqual([
          { label: 'Emma Ruth Rundle' },
          { label: 'Shows' },
        ])
      })

      it('are carried into the first save, and their own list is left as it was', () => {
        localStorage.setItem(LABEL_ONLY_KEY, JSON.stringify(labelOnly))
        const { result } = renderHook(() => useCommandPalette())

        act(() => {
          result.current.addRecentSearch({ label: 'Low', href: '/artists/low' })
        })

        expect(storedRecents()).toEqual([
          { label: 'Low', href: '/artists/low' },
          { label: 'Emma Ruth Rundle' },
          { label: 'Shows' },
        ])
        // An older tab still reads this list, and reads only strings.
        expect(storedUnder(LABEL_ONLY_KEY)).toEqual(labelOnly)
      })

      it('are not read once anything has been saved, even if an older tab writes more', () => {
        const { result } = renderHook(() => useCommandPalette())
        act(() => {
          result.current.addRecentSearch({ label: 'Low', href: '/artists/low' })
        })
        localStorage.setItem(LABEL_ONLY_KEY, JSON.stringify(['Venues']))

        expect(result.current.getRecentSearches()).toEqual([
          { label: 'Low', href: '/artists/low' },
        ])
      })

      it('do not come back when the clear cannot write', () => {
        localStorage.setItem(LABEL_ONLY_KEY, JSON.stringify(labelOnly))
        const { result } = renderHook(() => useCommandPalette())
        const setItem = vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
          throw new DOMException('full', 'QuotaExceededError')
        })
        try {
          act(() => {
            result.current.clearRecentSearches()
          })
        } finally {
          setItem.mockRestore()
        }

        expect(result.current.getRecentSearches()).toEqual([])
      })

      it('are not read after a clear, even if an older tab writes more', () => {
        localStorage.setItem(LABEL_ONLY_KEY, JSON.stringify(labelOnly))
        const { result } = renderHook(() => useCommandPalette())
        act(() => {
          result.current.clearRecentSearches()
        })
        localStorage.setItem(LABEL_ONLY_KEY, JSON.stringify(['Venues']))

        expect(result.current.getRecentSearches()).toEqual([])
      })

      it('do not come back after the recents are cleared', () => {
        localStorage.setItem(LABEL_ONLY_KEY, JSON.stringify(labelOnly))
        const { result } = renderHook(() => useCommandPalette())

        act(() => {
          result.current.addRecentSearch({ label: 'Low', href: '/artists/low' })
          result.current.clearRecentSearches()
        })

        expect(result.current.getRecentSearches()).toEqual([])
        expect(storedRecents()).toEqual([])
        expect(localStorage.getItem(LABEL_ONLY_KEY)).toBeNull()
      })

      it('are cleared when they are all there is', () => {
        localStorage.setItem(LABEL_ONLY_KEY, JSON.stringify(labelOnly))
        const { result } = renderHook(() => useCommandPalette())

        act(() => {
          result.current.clearRecentSearches()
        })

        expect(result.current.getRecentSearches()).toEqual([])
      })
    })

    it('keeps an entity with its path, and a page as its label alone', () => {
      const { result } = renderHook(() => useCommandPalette())

      act(() => {
        result.current.addRecentSearch({ label: 'Shows' })
        result.current.addRecentSearch({ label: 'Sunn O)))', href: '/artists/sunn-o' })
      })

      expect(result.current.getRecentSearches()).toEqual([
        { label: 'Sunn O)))', href: '/artists/sunn-o' },
        { label: 'Shows' },
      ])
      expect(storedRecents()).toEqual([
        { label: 'Sunn O)))', href: '/artists/sunn-o' },
        { label: 'Shows' },
      ])
      expect(localStorage.getItem(LABEL_ONLY_KEY)).toBeNull()
    })

    it('treats one path as one entry, whatever it is called', () => {
      const { result } = renderHook(() => useCommandPalette())

      act(() => {
        result.current.addRecentSearch({ label: 'Old Name', href: '/artists/one' })
        result.current.addRecentSearch({ label: 'Shows' })
        result.current.addRecentSearch({ label: 'New Name', href: '/artists/one' })
      })

      expect(result.current.getRecentSearches()).toEqual([
        { label: 'New Name', href: '/artists/one' },
        { label: 'Shows' },
      ])
    })

    it('keeps two paths, and a bare label, that share a name as separate entries', () => {
      const { result } = renderHook(() => useCommandPalette())

      act(() => {
        result.current.addRecentSearch({ label: 'Low' })
        result.current.addRecentSearch({ label: 'Low', href: '/venues/low' })
        result.current.addRecentSearch({ label: 'Low', href: '/artists/low' })
      })

      expect(result.current.getRecentSearches()).toEqual([
        { label: 'Low', href: '/artists/low' },
        { label: 'Low', href: '/venues/low' },
        { label: 'Low' },
      ])
    })

    it.each([
      ['a protocol-relative address', '//evil.example/artists/x'],
      ['a backslash the browser reads as a slash', '/\\evil.example/x'],
      ['a tab the browser drops', '/\t/evil.example/x'],
      ['an absolute address', 'https://evil.example/artists/x'],
      ['a script address', 'javascript:alert(1)'],
      ['a path with no leading slash', 'artists/x'],
      ['an empty path', ''],
      ['a path that is not text', 5],
      ['an empty value where a path would be', null],
    ])('drops a stored entry whose path is %s', (_what, href) => {
      localStorage.setItem(
        RECENTS_KEY,
        JSON.stringify([
          { label: 'Bad', href },
          { label: 'Good', href: '/artists/good?tab=shows#graph' },
        ])
      )
      const { result } = renderHook(() => useCommandPalette())

      expect(result.current.getRecentSearches()).toEqual([
        { label: 'Good', href: '/artists/good?tab=shows#graph' },
      ])
    })

    it.each([[5], [null], [''], ['   ']])(
      'drops a stored entry whose label is %j',
      label => {
        localStorage.setItem(
          RECENTS_KEY,
          JSON.stringify([{ label, href: '/artists/x' }, { label }])
        )
        const { result } = renderHook(() => useCommandPalette())

        expect(result.current.getRecentSearches()).toEqual([])
      }
    )

    it('reads no more than 5 recents from a longer stored list', () => {
      const labels = ['A', 'B', 'C', 'D', 'E', 'F', 'G']
      localStorage.setItem(RECENTS_KEY, JSON.stringify(labels.map(label => ({ label }))))
      const { result } = renderHook(() => useCommandPalette())

      expect(result.current.getRecentSearches()).toEqual(
        labels.slice(0, 5).map(label => ({ label }))
      )
    })

    it('should limit to 5 recent searches', () => {
      const { result } = renderHook(() => useCommandPalette())

      act(() => {
        for (const label of ['A', 'B', 'C', 'D', 'E', 'F']) {
          result.current.addRecentSearch({ label })
        }
      })

      const recent = result.current.getRecentSearches()
      expect(recent).toHaveLength(5)
      expect(recent[0]).toEqual({ label: 'F' })
      expect(recent).not.toContainEqual({ label: 'A' })
    })

    it('should not add empty/whitespace searches', () => {
      const { result } = renderHook(() => useCommandPalette())

      act(() => {
        result.current.addRecentSearch({ label: '' })
        result.current.addRecentSearch({ label: '   ', href: '/artists/x' })
      })
      expect(result.current.getRecentSearches()).toEqual([])
    })

    it('should clear recent searches', () => {
      const { result } = renderHook(() => useCommandPalette())

      act(() => {
        result.current.addRecentSearch({ label: 'Shows' })
        result.current.addRecentSearch({ label: 'Artists' })
        result.current.clearRecentSearches()
      })

      expect(result.current.getRecentSearches()).toEqual([])
    })

    it('leaves no recents behind when the clear cannot write', () => {
      const { result } = renderHook(() => useCommandPalette())
      act(() => {
        result.current.addRecentSearch({ label: 'Low', href: '/artists/low' })
      })
      const setItem = vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
        throw new DOMException('full', 'QuotaExceededError')
      })
      try {
        act(() => {
          result.current.clearRecentSearches()
        })
      } finally {
        setItem.mockRestore()
      }

      expect(result.current.getRecentSearches()).toEqual([])
    })

  })

  describe('cleanup', () => {
    it('should remove keyboard listener on unmount', () => {
      const removeEventListenerSpy = vi.spyOn(document, 'removeEventListener')
      const { unmount } = renderHook(() => useCommandPalette())

      unmount()

      expect(removeEventListenerSpy).toHaveBeenCalledWith(
        'keydown',
        expect.any(Function)
      )
    })
  })
})
