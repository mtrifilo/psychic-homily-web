import { isUserFacing } from './coverage'
import { filesOfMerge, firstParentCommits, latestStageCheck, STAGE_CHECK_HEADING, type StageCheck } from './repo'
import type { Shell } from './shell'

/**
 * promote-gate: which pull requests merged in a release range are
 * user-facing by the path rule, and what their stage check comment says. It
 * informs the promote; it does not block it.
 */

export interface GateRow {
  sha: string
  subject: string
  pr: number | null
  userFacing: number
  /** The newest trusted stage check comment's result; null when there is none. Read only for user-facing pull requests. */
  check: StageCheck | null
}

export interface GateResult {
  rows: GateRow[]
  /** User-facing merged pull requests with no stage check comment. */
  lacking: GateRow[]
  /** User-facing merged pull requests whose stage check did not fully pass. */
  notPassed: GateRow[]
  /** First-parent commits that name no pull request (pushed straight to main). */
  direct: GateRow[]
}

export function promoteGate(shell: Shell, range: string, cwd: string): GateResult {
  const rows: GateRow[] = firstParentCommits(shell, range, cwd).map(c => {
    const userFacing = filesOfMerge(shell, c.sha, cwd).filter(p => isUserFacing(p)).length
    const check = c.pr !== null && userFacing > 0 ? latestStageCheck(shell, c.pr, cwd) : null
    return { sha: c.sha, subject: c.subject, pr: c.pr, userFacing, check }
  })
  const facing = rows.filter(r => r.pr !== null && r.userFacing > 0)
  return {
    rows,
    lacking: facing.filter(r => r.check === null),
    notPassed: facing.filter(r => r.check === 'fail' || r.check === 'partial'),
    direct: rows.filter(r => r.pr === null),
  }
}

const CHECK_LABEL: Record<StageCheck, string> = { pass: 'PASS', partial: 'PARTIAL', fail: 'FAIL', unstated: 'by hand (no result line)' }

export function renderGate(range: string, g: GateResult): string {
  const merged = g.rows.filter(r => r.pr !== null)
  const facing = merged.filter(r => r.userFacing > 0)
  const out = [`${range}: ${merged.length} merged pull request(s), ${facing.length} user-facing by the path rule`]
  for (const r of g.rows) {
    const what = r.pr === null ? 'not a pull request merge' : r.userFacing ? `user-facing (${r.userFacing} path(s)), stage check: ${r.check ? CHECK_LABEL[r.check] : 'NONE'}` : 'not user-facing'
    // A merge's subject is "Merge pull request #N from owner/branch"; the branch says more.
    const label = r.subject.replace(/^Merge pull request #\d+ from [^/\s]+\//, '')
    out.push(`  ${r.pr === null ? r.sha.slice(0, 9) : `#${r.pr}`}  ${what}  ${label.slice(0, 90)}`)
  }
  out.push(
    g.lacking.length
      ? `Lacking a "${STAGE_CHECK_HEADING}" comment (${g.lacking.length}): ${g.lacking.map(r => `#${r.pr}`).join(' ')}`
      : `Every user-facing pull request in the range has a "${STAGE_CHECK_HEADING}" comment.`
  )
  if (g.notPassed.length) out.push(`Stage check reported FAIL or PARTIAL (${g.notPassed.length}): ${g.notPassed.map(r => `#${r.pr} ${CHECK_LABEL[r.check!]}`).join(', ')}`)
  if (g.direct.length) out.push(`Commits on main's first-parent line that name no pull request (check by hand): ${g.direct.map(r => r.sha.slice(0, 9)).join(' ')}`)
  return out.join('\n')
}
