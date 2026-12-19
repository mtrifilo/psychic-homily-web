import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  anyCommentsEnabled,
  discussionsEnabled,
  fieldNotesEnabled,
} from './featureSwitches'
import { TIERS, tierPermissions } from './tiers'

afterEach(() => {
  vi.unstubAllEnvs()
})

function setSwitches(discussions: string | undefined, fieldNotes: string | undefined) {
  vi.stubEnv('NEXT_PUBLIC_DISCUSSIONS_ENABLED', discussions)
  vi.stubEnv('NEXT_PUBLIC_FIELD_NOTES_ENABLED', fieldNotes)
}

describe('feature switches', () => {
  it('are off when unset or empty', () => {
    setSwitches(undefined, '')
    expect(discussionsEnabled()).toBe(false)
    expect(fieldNotesEnabled()).toBe(false)
    expect(anyCommentsEnabled()).toBe(false)
  })

  // The backend parses its half with Go's strconv.ParseBool; a value that
  // turns one side on must turn the other on too.
  it.each(['1', 't', 'T', 'true', 'TRUE', 'True'])('read %s as on, as the backend does', value => {
    setSwitches(value, value)
    expect(discussionsEnabled()).toBe(true)
    expect(fieldNotesEnabled()).toBe(true)
  })

  it.each(['yes', 'on', 'false', '0', ' true'])('read %s as off', value => {
    setSwitches(value, value)
    expect(discussionsEnabled()).toBe(false)
    expect(fieldNotesEnabled()).toBe(false)
  })

  it('count either switch as comments being on', () => {
    setSwitches('', 'true')
    expect(anyCommentsEnabled()).toBe(true)
    setSwitches('true', '')
    expect(anyCommentsEnabled()).toBe(true)
  })
})

describe('tier permissions', () => {
  const newUser = TIERS.find(t => t.tier === 'new_user')!

  it('list commenting only while a comment feature is on', () => {
    setSwitches('', '')
    expect(tierPermissions(newUser).join(' ')).not.toMatch(/comment|field note/i)

    setSwitches('true', '')
    expect(tierPermissions(newUser)).toContain('Comment and post field notes (held for review)')
  })

  it('keep the commenting line last, where it was', () => {
    setSwitches('true', 'true')
    const permissions = tierPermissions(newUser)
    expect(permissions[permissions.length - 1]).toBe('Comment and post field notes (held for review)')
  })
})
