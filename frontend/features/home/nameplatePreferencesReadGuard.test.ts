import { describe, it, expect } from 'vitest'
import fs from 'node:fs'
import path from 'node:path'

/**
 * Source guard: the nameplate preference fields are read in exactly one place.
 *
 * An account with no stored preferences has no `preferences` object in the
 * profile payload, so reading `nameplate_motion` or `nameplate_pause_button`
 * straight off the payload (or through readProfilePreference, which turns
 * absence into null) gets `undefined` or `null` for that account, and a switch
 * or a check built on it reads OFF for someone who never turned anything off.
 * resolveNameplatePreferences is the one function that knows absence means
 * on, so no other source file may name the fields.
 *
 * A file that legitimately has to name them, such as the hook whose PATCH body
 * sends them, joins ALLOWED with the reason it is not a read.
 */

const FRONTEND = path.resolve(__dirname, '..', '..')

const ALLOWED = new Map<string, string>([
  ['features/home/nameplatePreferences.ts', 'the resolver itself'],
  [
    'features/auth/hooks/useAuth.ts',
    'declares the fields on the hand-written profile type',
  ],
  [
    'features/home/hooks/useNameplatePreferences.ts',
    'the PATCH body, the optimistic cache write, and the raw value a failed write restores; it never decides on or off from it',
  ],
])

const FIELD = /\bnameplate_(?:motion|pause_button)\b/

const sourceFiles = ['app', 'components', 'features', 'lib']
  .flatMap(dir =>
    fs
      .readdirSync(path.join(FRONTEND, dir), { recursive: true, encoding: 'utf8' })
      .map(file => path.join(dir, file).split(path.sep).join('/'))
  )
  .filter(file => /\.tsx?$/.test(file) && !/\.test\.tsx?$/.test(file))

// Comments may name the fields; only code counts.
const code = (source: string) =>
  source.replace(/\/\*[\s\S]*?\*\//g, '').replace(/^\s*\/\/.*$/gm, '')

describe('nameplate preference reads', () => {
  it('lists only files that exist and still name the fields', () => {
    for (const file of ALLOWED.keys()) {
      const full = path.join(FRONTEND, file)
      expect(fs.existsSync(full), `${file} is in ALLOWED but does not exist`).toBe(true)
      expect(
        FIELD.test(code(fs.readFileSync(full, 'utf8'))),
        `${file} no longer names the fields; drop it from ALLOWED`
      ).toBe(true)
    }
  })

  it('go through resolveNameplatePreferences everywhere else', () => {
    const offenders = sourceFiles.filter(
      file =>
        !ALLOWED.has(file) &&
        FIELD.test(code(fs.readFileSync(path.join(FRONTEND, file), 'utf8')))
    )
    expect(
      offenders,
      'read nameplate preferences with resolveNameplatePreferences from features/home/nameplatePreferences; it is the only code that reads an absent value as on'
    ).toEqual([])
  })
})
