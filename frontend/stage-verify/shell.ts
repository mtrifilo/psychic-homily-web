import { spawnSync } from 'node:child_process'

/**
 * The one way the driver's repository commands (affected, post-merge,
 * promote-gate) run git, gh, railway, vercel and go. Callers get the output
 * back and decide what to print; nothing here prints, because these tools can
 * answer with values that must stay out of a transcript (deployment metadata,
 * a database host). Tests pass a fake.
 */
export interface ShellResult {
  code: number
  stdout: string
  stderr: string
}

export type Shell = (command: string, args: readonly string[], options?: { cwd?: string; timeoutMs?: number }) => ShellResult

export const realShell: Shell = (command, args, options = {}) => {
  const r = spawnSync(command, args, {
    cwd: options.cwd,
    encoding: 'utf8',
    maxBuffer: 64 * 1024 * 1024,
    timeout: options.timeoutMs ?? 120_000,
    // No terminal: a CLI that would prompt fails instead of waiting.
    stdio: ['ignore', 'pipe', 'pipe'],
  })
  return { code: r.status ?? 1, stdout: r.stdout ?? '', stderr: r.error ? String(r.error.message) : (r.stderr ?? '') }
}

export class ShellError extends Error {}

/** Runs a command that must succeed and returns its stdout. */
export function must(shell: Shell, command: string, args: readonly string[], options?: { cwd?: string; timeoutMs?: number }): string {
  const r = shell(command, args, options)
  if (r.code !== 0) {
    // Only the command name and the first line of stderr: the rest of a
    // failing CLI's output is not ours to print.
    const first = r.stderr.split('\n').find(l => l.trim()) ?? ''
    throw new ShellError(`${command} ${args[0] ?? ''} exited ${r.code}${first ? `: ${first.slice(0, 200)}` : ''}`)
  }
  return r.stdout
}
