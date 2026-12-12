import { spawn } from 'node:child_process'

/**
 * Runs one driver command (an `entry` run) in its own process, so each run
 * gets a fresh runtime and browser and a run that hangs can be stopped.
 *
 * Stopping is SIGTERM first: the driver's own handler then writes the run's
 * partial facts and exits, and Playwright's exit handler kills the browser's
 * process group, which Playwright starts detached and which a SIGKILL of the
 * driver would leave running. Only a process still alive STOP_GRACE_MS after
 * the SIGTERM gets SIGKILL.
 *
 * The result is the process's exit status; a process ended by a signal is a
 * failure (1), never a pass.
 */
export const STOP_GRACE_MS = 20_000

const FAILED = 1

export function runEntryProcess(
  command: string,
  args: readonly string[],
  o: { cwd: string; signal: AbortSignal; stopGraceMs?: number }
): Promise<number> {
  return new Promise(done => {
    const child = spawn(command, args, { cwd: o.cwd, stdio: ['ignore', 'inherit', 'inherit'] })
    let killTimer: ReturnType<typeof setTimeout> | undefined
    const stop = () => {
      if (child.exitCode !== null || child.signalCode !== null) return
      child.kill('SIGTERM')
      killTimer = setTimeout(() => {
        if (child.exitCode === null && child.signalCode === null) child.kill('SIGKILL')
      }, o.stopGraceMs ?? STOP_GRACE_MS)
    }
    if (o.signal.aborted) stop()
    else o.signal.addEventListener('abort', stop, { once: true })
    // A process that could not start reports here, and may never report close.
    child.on('error', () => done(FAILED))
    child.on('close', code => {
      clearTimeout(killTimer)
      o.signal.removeEventListener('abort', stop)
      done(code ?? FAILED)
    })
  })
}
