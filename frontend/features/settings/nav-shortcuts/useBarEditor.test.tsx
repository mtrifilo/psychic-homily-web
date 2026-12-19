import { describe, it, expect, vi, beforeEach } from 'vitest'
import { act, renderHook } from '@testing-library/react'
import type { NavShortcutsDocument } from '@/components/layout/nav/navShortcuts'
import { useBarEditor } from './useBarEditor'
import { answerAsServer, clientStoring, withClient } from '@/test/navShortcutsEditor'

const apiRequest = vi.fn()
vi.mock('@/lib/api', async importOriginal => ({
  ...(await importOriginal<object>()),
  apiRequest: (...args: unknown[]) => apiRequest(...args),
}))
vi.mock('@/features/auth/hooks/useAuth', async () => ({
  useProfile: (await import('@/test/navShortcutsEditor')).useCachedProfile,
}))
vi.mock('@/lib/context/AuthContext', async () => ({
  useAuthContext: (await import('@/test/navShortcutsEditor')).useEditorViewer,
}))

function editorFor(stored: NavShortcutsDocument | null | undefined) {
  const client = clientStoring(stored)
  const { result } = renderHook(() => useBarEditor('top_bar', id => id), {
    wrapper: withClient(client),
  })
  // A save joins the mutation cache in the same tick as the press that
  // starts it. Its requests go out later, so a count of requests taken right
  // after a press would be 0 whether a save was started or not.
  const savesStarted = () => client.getMutationCache().getAll().length
  return { editor: result, savesStarted }
}

beforeEach(() => {
  apiRequest.mockReset()
  apiRequest.mockImplementation(answerAsServer)
})

// The cards disable their controls on the same rules. These hold the rules in
// the editor itself, for a control that is pressed anyway.
describe('useBarEditor', () => {
  it.each([
    { stored: undefined, when: 'the profile has not been read' },
    { stored: { version: 2, top_bar: ['home'] }, when: 'the stored document is of another version' },
  ])('saves nothing and opens no list while $when', ({ stored }) => {
    const { editor, savesStarted } = editorFor(stored)

    act(() => {
      editor.current.moveButton(0, 'right').onClick()
      editor.current.removeButton(0).onClick()
      editor.current.footerProps.onReset()
      editor.current.changeButton(0).onClick()
      editor.current.addButton.onClick()
    })

    expect(editor.current.changeButton(0).disabled).toBe(true)
    expect(editor.current.footerProps.canReset).toBe(false)
    expect(editor.current.listProps.open).toBe(false)
    act(() => editor.current.listProps.onChoose('venues'))
    expect(savesStarted()).toBe(0)
  })

  it('opens no list for a seventh link', () => {
    const { editor } = editorFor(null)
    expect(editor.current.ids).toHaveLength(6)
    expect(editor.current.isFull).toBe(true)

    act(() => editor.current.addButton.onClick())

    expect(editor.current.listProps.open).toBe(false)
  })

  it('does not reset a bar the account stores no list for', () => {
    const { editor, savesStarted } = editorFor({ version: 1, bottom_bar: ['atlas', 'browse', 'radio'] })

    act(() => editor.current.footerProps.onReset())

    expect(savesStarted()).toBe(0)
  })
})
