import { existsSync, mkdtempSync, readFileSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { runEntryProcess } from './entryProcess'

// Real processes: a child (standing in for an entry run) and, where it
// matters, a grandchild started detached in its own process group, the way
// Playwright starts its browser.

const NODE = process.execPath

const WELL_BEHAVED = `
const { spawn } = require('node:child_process')
const fs = require('node:fs')
const gc = spawn(process.execPath, ['-e', 'setInterval(() => {}, 1000)'], { detached: true, stdio: 'ignore' })
process.on('SIGTERM', () => {
  try { process.kill(-gc.pid, 'SIGKILL') } catch {}
  process.exit(143)
})
fs.writeFileSync(process.argv[1], process.pid + ' ' + gc.pid)
setInterval(() => {}, 1000)
`

const IGNORES_SIGTERM = `
const fs = require('node:fs')
process.on('SIGTERM', () => {})
fs.writeFileSync(process.argv[1], String(process.pid))
setInterval(() => {}, 1000)
`

function alive(pid: number): boolean {
  try {
    process.kill(pid, 0)
    return true
  } catch (err) {
    return (err as NodeJS.ErrnoException).code === 'EPERM'
  }
}

async function until(test: () => boolean, ms: number): Promise<boolean> {
  const end = Date.now() + ms
  while (Date.now() < end) {
    if (test()) return true
    await new Promise(r => setTimeout(r, 20))
  }
  return test()
}

describe('runEntryProcess', () => {
  let dir: string
  let pidFile: string
  beforeEach(() => {
    dir = mkdtempSync(join(tmpdir(), 'entry-process-'))
    pidFile = join(dir, 'pids')
  })
  afterEach(() => {
    // Leave nothing behind, whatever the test did: each recorded pid, and
    // the grandchild's whole process group.
    if (existsSync(pidFile)) {
      const pids = readFileSync(pidFile, 'utf8').trim().split(/\s+/).map(Number)
      for (const pid of pids) {
        for (const target of [pid, -pid]) {
          try {
            process.kill(target, 'SIGKILL')
          } catch {
            // already gone
          }
        }
      }
    }
    rmSync(dir, { recursive: true, force: true })
  })

  it('returns the exit status of a process that ends by itself', async () => {
    const never = new AbortController().signal
    expect(await runEntryProcess(NODE, ['-e', 'process.exit(0)'], { cwd: dir, signal: never })).toBe(0)
    expect(await runEntryProcess(NODE, ['-e', 'process.exit(3)'], { cwd: dir, signal: never })).toBe(3)
  })

  it('stops with SIGTERM, so the child closes its own detached grandchild, and reports a failure', async () => {
    const stop = new AbortController()
    const run = runEntryProcess(NODE, ['-e', WELL_BEHAVED, pidFile], { cwd: dir, signal: stop.signal, stopGraceMs: 5_000 })
    expect(await until(() => existsSync(pidFile) && readFileSync(pidFile, 'utf8').includes(' '), 5_000)).toBe(true)
    const [child, grandchild] = readFileSync(pidFile, 'utf8').split(' ').map(Number)
    expect(alive(grandchild)).toBe(true)
    const started = Date.now()
    stop.abort()
    const status = await run
    expect(status).not.toBe(0)
    // Well before the 5 s grace: the child's own handler ran.
    expect(Date.now() - started).toBeLessThan(2_000)
    expect(await until(() => !alive(child) && !alive(grandchild), 2_000)).toBe(true)
  })

  it('kills a child that ignores SIGTERM once the grace runs out, and never reports it as a pass', async () => {
    const stop = new AbortController()
    const run = runEntryProcess(NODE, ['-e', IGNORES_SIGTERM, pidFile], { cwd: dir, signal: stop.signal, stopGraceMs: 300 })
    expect(await until(() => existsSync(pidFile), 5_000)).toBe(true)
    const child = Number(readFileSync(pidFile, 'utf8'))
    const started = Date.now()
    stop.abort()
    const status = await run
    const took = Date.now() - started
    expect(status).toBe(1)
    expect(took).toBeGreaterThanOrEqual(290)
    expect(took).toBeLessThan(3_000)
    expect(alive(child)).toBe(false)
  })
})
