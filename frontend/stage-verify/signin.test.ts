import { createHmac } from 'node:crypto'
import { chmodSync, existsSync, readFileSync, writeFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { afterEach, describe, expect, it } from 'vitest'
import { BYPASS_ENV } from './bypass'
import { Redactor } from './redact'
import { Refusal } from './refusal'
import { DISPATCH_JWT_SECRET, goMinter, LOCAL_ACCOUNTS, localSignInLink, stageSignInLink, type Exec, type Minter } from './signin'
import { localTarget, resolveTarget } from './targets'

const FAKE_TOKEN = 'eyJhbGciOiJIUzI1NiJ9.eyJ1c2VyX2lkIjo0fQ.c2lnbmF0dXJlLXZhbHVl'
const STAGE_LINK = `https://stage.psychichomily.com/auth/magic-link?token=${FAKE_TOKEN}`

function minterWriting(content: string, mode = 0o600): { mint: Minter; files: string[] } {
  const files: string[] = []
  return {
    files,
    mint: async (_role, outFile) => {
      files.push(outFile)
      writeFileSync(outFile, content + '\n', { mode })
      chmodSync(outFile, mode)
    },
  }
}

describe('stageSignInLink', () => {
  it('reads the link, deletes its scratch folder and teaches the redactor both link and token', async () => {
    const redactor = new Redactor()
    const { mint, files } = minterWriting(STAGE_LINK)
    const link = await stageSignInLink('user', mint, redactor)
    expect(link).toBe(STAGE_LINK)
    expect(existsSync(files[0])).toBe(false)
    expect(existsSync(dirname(files[0]))).toBe(false)
    expect(redactor.text(`at ${link}`)).toBe('at <redacted>')
    expect(redactor.text(`token ${FAKE_TOKEN}`)).toBe('token <redacted>')
  })

  it('refuses a link file others can read, and still deletes it', async () => {
    const { mint, files } = minterWriting(STAGE_LINK, 0o644)
    await expect(stageSignInLink('user', mint, new Redactor())).rejects.toThrow(/readable by others/)
    expect(existsSync(files[0])).toBe(false)
  })

  it.each([
    ['production', `https://www.psychichomily.com/auth/magic-link?token=${FAKE_TOKEN}`],
    ['another page', `https://stage.psychichomily.com/settings?token=${FAKE_TOKEN}`],
    ['no token', 'https://stage.psychichomily.com/auth/magic-link'],
    ['not a URL', 'garbage'],
  ])('refuses a link to %s without quoting it', async (_, content) => {
    const err = await stageSignInLink('admin', minterWriting(content).mint, new Redactor()).catch(e => e)
    expect(err).toBeInstanceOf(Refusal)
    expect(err.message).not.toContain(FAKE_TOKEN)
    expect(err.message).not.toContain('garbage')
  })

  it('deletes the scratch folder when the minter fails', async () => {
    let seen = ''
    const failing: Minter = async (_role, outFile) => {
      seen = outFile
      writeFileSync(outFile, STAGE_LINK)
      throw new Refusal('mint failed')
    }
    await expect(stageSignInLink('user', failing, new Redactor())).rejects.toThrow('mint failed')
    expect(existsSync(dirname(seen))).toBe(false)
  })
})

describe('goMinter', () => {
  const saved = process.env[BYPASS_ENV]
  afterEach(() => {
    if (saved === undefined) delete process.env[BYPASS_ENV]
    else process.env[BYPASS_ENV] = saved
  })

  it('runs the stage command from the backend folder and gives it no bypass secret', async () => {
    process.env[BYPASS_ENV] = 'a-bypass-secret-the-child-must-not-see'
    const calls: Parameters<Exec>[] = []
    const exec: Exec = async (...args) => {
      calls.push(args)
    }
    await goMinter('/checkout/backend', new Redactor(), exec)('admin', '/tmp/x/link')
    const [file, args, options] = calls[0]
    expect(file).toBe('go')
    expect(args).toEqual(['run', './cmd/stage-sign-in-link', '--role', 'admin', '--out', '/tmp/x/link'])
    expect(options.cwd).toBe('/checkout/backend')
    expect(options.env[BYPASS_ENV]).toBeUndefined()
  })

  it('reports a failure with its output redacted', async () => {
    const exec: Exec = async () => {
      throw Object.assign(new Error('exit 1'), { stderr: `refusing: account someone+psy-stage-user@example.com\n${STAGE_LINK}` })
    }
    const err = await goMinter('/b', new Redactor(), exec)('user', '/tmp/x/link').catch(e => e)
    expect(err).toBeInstanceOf(Refusal)
    expect(err.message).toContain('<address>')
    expect(err.message).not.toContain('example.com')
    expect(err.message).not.toContain(FAKE_TOKEN)
  })
})

const isolated = localTarget('/wt', () =>
  [
    'STACK_MODE=isolated',
    'STACK_FRONTEND_URL=http://localhost:56203',
    'STACK_POSTGRES_URL=postgres://dispatchuser:dispatchpassword@localhost:56201/dispatchdb',
  ].join('\n')
)

describe('localSignInLink', () => {
  it('signs a magic-link token for the seeded account with the dispatch secret', async () => {
    const redactor = new Redactor()
    const link = await localSignInLink('user', isolated, redactor, async (_url, email) => (email === LOCAL_ACCOUNTS.user ? 7 : 0))
    const url = new URL(link)
    expect(url.origin).toBe('http://localhost:56203')
    expect(url.pathname).toBe('/auth/magic-link')
    const token = url.searchParams.get('token')!
    const [header, payload, signature] = token.split('.')
    expect(signature).toBe(createHmac('sha256', DISPATCH_JWT_SECRET).update(`${header}.${payload}`).digest('base64url'))
    expect(JSON.parse(Buffer.from(header, 'base64url').toString())).toEqual({ alg: 'HS256', typ: 'JWT' })
    const claims = JSON.parse(Buffer.from(payload, 'base64url').toString())
    expect(claims).toMatchObject({ user_id: 7, email: LOCAL_ACCOUNTS.user, iss: 'psychic-homily-backend', sub: 'magic-link' })
    expect(claims.exp - claims.iat).toBe(900)
    expect(redactor.text(token)).toBe('<redacted>')
  })

  it('refuses stage, a shared stack and a missing account', async () => {
    await expect(localSignInLink('user', resolveTarget('stage', '/x'), new Redactor(), async () => 1)).rejects.toThrow(Refusal)
    const shared = localTarget('/wt', () => 'STACK_MODE=shared\nSTACK_FRONTEND_URL=http://localhost:56210')
    await expect(localSignInLink('user', shared, new Redactor(), async () => 1)).rejects.toThrow(Refusal)
    await expect(localSignInLink('admin', isolated, new Redactor(), async () => Number.NaN)).rejects.toThrow(/no admin test account/)
  })

  it('uses the same secret as the dispatch stack', () => {
    const script = readFileSync(join(__dirname, '..', '..', 'scripts', 'dispatch', 'stack-up.sh'), 'utf8')
    expect(script).toContain(`JWT_SECRET_KEY=${DISPATCH_JWT_SECRET}`)
  })
})
