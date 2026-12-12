import { describe, it, expect } from 'vitest'
import type {
  UserPreferencesData,
  UserProfile,
} from '@/features/auth/hooks/useAuth'
import {
  resolveNameplatePreferences,
  type ProfileWithNameplatePreferences,
} from './nameplatePreferences'

const BOTH_ON = { motion: true, pauseButton: true }

function withPreferences(
  preferences: NonNullable<ProfileWithNameplatePreferences['user']>['preferences']
): ProfileWithNameplatePreferences {
  return { user: { preferences } }
}

describe('resolveNameplatePreferences', () => {
  describe('an unknown preference reads as on', () => {
    it.each([
      ['no profile', undefined],
      ['a null profile', null],
      ['a profile with no user', {}],
      ['a null user', { user: null }],
      ['a user with no preferences', { user: {} }],
      ['null preferences', withPreferences(null)],
      ['preferences naming neither field', withPreferences({})],
      [
        'both fields null',
        withPreferences({ nameplate_motion: null, nameplate_pause_button: null }),
      ],
    ])('%s', (_label, profile) => {
      expect(resolveNameplatePreferences(profile)).toEqual(BOTH_ON)
    })
  })

  it('reads motion as on when only the pause button is stored', () => {
    expect(
      resolveNameplatePreferences(withPreferences({ nameplate_pause_button: true }))
    ).toEqual(BOTH_ON)
  })

  it('reads the pause button as on when only motion is stored', () => {
    expect(
      resolveNameplatePreferences(withPreferences({ nameplate_motion: true }))
    ).toEqual(BOTH_ON)
  })

  it('reads an explicit false motion as off, leaving the pause button on', () => {
    expect(
      resolveNameplatePreferences(withPreferences({ nameplate_motion: false }))
    ).toEqual({ motion: false, pauseButton: true })
  })

  it('reads an explicit false pause button as off, leaving motion on', () => {
    expect(
      resolveNameplatePreferences(withPreferences({ nameplate_pause_button: false }))
    ).toEqual({ motion: true, pauseButton: false })
  })

  it('reads explicit trues as on', () => {
    expect(
      resolveNameplatePreferences(
        withPreferences({ nameplate_motion: true, nameplate_pause_button: true })
      )
    ).toEqual(BOTH_ON)
  })

  it('resolves the two independently in every stored combination', () => {
    for (const motion of [true, false]) {
      for (const pauseButton of [true, false]) {
        expect(
          resolveNameplatePreferences(
            withPreferences({
              nameplate_motion: motion,
              nameplate_pause_button: pauseButton,
            })
          )
        ).toEqual({ motion, pauseButton })
      }
    }
  })

  it('accepts the profile payload useProfile returns, unchanged', () => {
    // A compile-time contract: the hand-written profile type the hooks expose
    // must stay passable straight to the resolver, so no caller is tempted to
    // read the fields off the payload itself. `satisfies` keeps excess-property
    // checking on the preferences, so dropping a field from
    // UserPreferencesData fails to compile here.
    const preferences = { nameplate_motion: false } satisfies UserPreferencesData
    const profile: UserProfile = {
      success: true,
      message: 'ok',
      user: {
        id: 1,
        email: 'viewer@example.com',
        created_at: '2026-12-01T00:00:00Z',
        updated_at: '2026-12-01T00:00:00Z',
        preferences,
      } as NonNullable<UserProfile['user']>,
    }
    expect(resolveNameplatePreferences(profile)).toEqual({
      motion: false,
      pauseButton: true,
    })
  })
})
