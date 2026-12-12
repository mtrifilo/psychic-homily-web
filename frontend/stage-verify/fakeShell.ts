import type { Shell, ShellResult } from './shell'

/**
 * A Shell for tests: each rule matches a command line (command and args
 * joined by spaces) by prefix or pattern and answers it; anything unmatched
 * fails the test loudly instead of reaching a real CLI.
 */
export interface FakeRule {
  match: string | RegExp
  reply: Partial<ShellResult> | ((line: string) => Partial<ShellResult>)
}

export function fakeShell(rules: FakeRule[]): Shell & { calls: string[] } {
  const calls: string[] = []
  const shell = ((command: string, args: readonly string[]) => {
    const line = [command, ...args].join(' ')
    calls.push(line)
    const rule = rules.find(r => (typeof r.match === 'string' ? line.startsWith(r.match) : r.match.test(line)))
    if (!rule) throw new Error(`fake shell has no answer for: ${line}`)
    const reply = typeof rule.reply === 'function' ? rule.reply(line) : rule.reply
    return { code: 0, stdout: '', stderr: '', ...reply }
  }) as Shell & { calls: string[] }
  shell.calls = calls
  return shell
}
