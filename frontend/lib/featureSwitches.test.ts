import { readdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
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

// A mount of a hidden feature outside the files that read a switch would show
// the feature in production, where its routes answer 404. This catches a new
// mount that forgot the gate; it cannot tell whether a file that does read a
// switch wraps every mount, which the per-page tests cover.
describe('hidden-feature mount inventory', () => {
  const FRONTEND = join(__dirname, '..')
  // Any use of the comments feature (its components, hooks, endpoints and
  // keys all come from features/comments, by static or dynamic import), the
  // profile's field-notes list and hook, the reply permission setting, and
  // links to the sections' anchors.
  const MOUNT = /(?:from\s+|import\()\s*['"](?:@\/features\/|(?:\.\.\/)+)comments\b|<(ProfileFieldNotes|FieldNotesTeaser|ReplyPermissionSettings)\b|useUserFieldNotes\(|[Rr]eply permission|#discussion\b|#field-notes\b/
  // Files allowed to use the feature without reading a switch, each with why.
  const DEFINITIONS = [
    // The feature itself, and the switches.
    'features/comments/',
    'lib/featureSwitches.ts',
    // Define the profile list and its hook; PublicProfile gates the mount.
    'features/auth/hooks/useContributorProfile.ts',
    'features/profile/components/ProfileFieldNotes.tsx',
    // Defines the settings card; SettingsPanel gates the mount.
    'features/auth/components/settings/reply-permission-settings.tsx',
    // Admin moderation stays while a feature is hidden.
    'app/admin/',
    'lib/hooks/admin/',
    // Query keys only, for cache invalidation; issues no request.
    'lib/queryClient.ts',
  ]

  function sourceFiles(dir: string): string[] {
    return readdirSync(join(FRONTEND, dir), { recursive: true, encoding: 'utf8' })
      .map(file => `${dir}/${file}`)
      .filter(file => /\.tsx?$/.test(file) && !/\.(test|spec)\.tsx?$/.test(file))
  }

  it('finds every mount in a file that reads a feature switch', () => {
    const mounting = ['app', 'components', 'features', 'lib']
      .flatMap(sourceFiles)
      .filter(file => !DEFINITIONS.some(prefix => file.startsWith(prefix)))
      .filter(file => MOUNT.test(readFileSync(join(FRONTEND, file), 'utf8')))

    // Known mounts, one per kind of marker, so a pattern that stops matching
    // fails here instead of passing on an empty list.
    expect(mounting).toEqual(
      expect.arrayContaining([
        'features/shows/components/ShowDetail.tsx',
        'features/venues/components/VenueDetail.tsx',
        'features/collections/components/CollectionDetail.tsx',
        'features/scenes/components/VenuePanel.tsx',
        'features/profile/components/PublicProfile.tsx',
        'features/auth/components/settings/SettingsPanel.tsx',
        'features/settings/sections.ts',
        'features/charts/components/FeaturedCollectionCard.tsx',
      ]),
    )
    const ungated = mounting.filter(
      file => !readFileSync(join(FRONTEND, file), 'utf8').includes("from '@/lib/featureSwitches'"),
    )
    expect(ungated).toEqual([])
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
