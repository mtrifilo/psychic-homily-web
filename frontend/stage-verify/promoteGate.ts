import { isUserFacing } from './coverage'
import { broughtInBy, filesOfMerge, firstParentCommits, latestStageCheck, STAGE_CHECK_HEADING, type StageCheck } from './repo'
import type { Shell } from './shell'

/**
 * promote-gate: which pull requests merged in a release range are
 * user-facing by the path rule, and what their stage check comment says. A
 * batch merge is listed as the pull requests inside it. It
 * informs the promote; it does not block it.
 */

export interface GateRow {
  sha: string
  subject: string
  pr: number | null
  /** The batch merge that carried it to main; null when it is on main's own line. */
  batch: { sha: string; pr: number | null } | null
  userFacing: number
  /**
   * The newest trusted stage check comment's result: the pull request's own,
   * else the one on its batch; null when there is none. Read only for
   * user-facing pull requests.
   */
  check: StageCheck | null
  /** Whether check was read from the batch's pull request. */
  checkOnBatch: boolean
}

export interface GateResult {
  rows: GateRow[]
  /** User-facing merged pull requests with no stage check comment. */
  lacking: GateRow[]
  /** User-facing merged pull requests whose stage check did not fully pass. */
  notPassed: GateRow[]
  /**
   * Batches whose own stage check did not fully pass and is shown on no row,
   * because each user-facing pull request inside has a check of its own or
   * only a commit of no pull request is user-facing.
   */
  notPassedBatches: { batch: NonNullable<GateRow['batch']>; check: StageCheck }[]
  /** Commits that name no pull request: pushed straight to main, or made in a batch (a conflict fix). */
  direct: GateRow[]
}

export function promoteGate(shell: Shell, range: string, cwd: string): GateResult {
  const read = new Map<number, StageCheck | null>()
  const checkOn = (pr: number | null): StageCheck | null => {
    if (pr === null) return null
    if (!read.has(pr)) read.set(pr, latestStageCheck(shell, pr, cwd))
    return read.get(pr) ?? null
  }
  const commits = firstParentCommits(shell, range, cwd).flatMap(c => broughtInBy(shell, c, cwd))
  const rows: GateRow[] = commits.map(c => {
    const userFacing = filesOfMerge(shell, c.sha, cwd).filter(p => isUserFacing(p)).length
    const wanted = c.pr !== null && userFacing > 0
    const own = wanted ? checkOn(c.pr) : null
    const check = own ?? (wanted && c.batch ? checkOn(c.batch.pr) : null)
    return { sha: c.sha, subject: c.subject, pr: c.pr, batch: c.batch && { sha: c.batch.sha, pr: c.batch.pr }, userFacing, check, checkOnBatch: own === null && check !== null }
  })
  const facing = rows.filter(r => r.pr !== null && r.userFacing > 0)
  const batches = new Map(rows.filter(r => r.userFacing > 0).flatMap(r => (r.batch ? [[r.batch.sha, r.batch] as const] : [])))
  const notPassedBatches = [...batches.values()].flatMap(batch => {
    const check = checkOn(batch.pr)
    const shown = facing.some(r => r.checkOnBatch && r.batch?.sha === batch.sha)
    return !shown && (check === 'fail' || check === 'partial') ? [{ batch, check }] : []
  })
  return {
    rows,
    lacking: facing.filter(r => r.check === null),
    notPassed: facing.filter(r => r.check === 'fail' || r.check === 'partial'),
    notPassedBatches,
    direct: rows.filter(r => r.pr === null),
  }
}

const CHECK_LABEL: Record<StageCheck, string> = { pass: 'PASS', partial: 'PARTIAL', fail: 'FAIL', unstated: 'by hand (no result line)' }

function batchName(batch: NonNullable<GateRow['batch']>): string {
  return batch.pr === null ? `batch ${batch.sha.slice(0, 9)}` : `batch #${batch.pr}`
}

function checkText(r: GateRow): string {
  if (!r.check) return 'NONE'
  return `${CHECK_LABEL[r.check]}${r.checkOnBatch && r.batch ? ` on ${batchName(r.batch)}` : ''}`
}

export function renderGate(range: string, g: GateResult): string {
  const merged = g.rows.filter(r => r.pr !== null)
  const facing = merged.filter(r => r.userFacing > 0)
  const out = [`${range}: ${merged.length} merged pull request(s), ${facing.length} user-facing by the path rule`]
  for (const r of g.rows) {
    const what = r.pr === null ? `not a pull request merge${r.batch && r.userFacing ? `, user-facing (${r.userFacing} path(s))` : ''}` : r.userFacing ? `user-facing (${r.userFacing} path(s)), stage check: ${checkText(r)}` : 'not user-facing'
    // A merge's subject is "Merge pull request #N from owner/branch"; the branch says more.
    const label = r.subject.replace(/^Merge pull request #\d+ from [^/\s]+\//, '')
    out.push(`  ${r.pr === null ? r.sha.slice(0, 9) : `#${r.pr}`}  ${what}  ${label.slice(0, 90)}${r.batch ? `  [${batchName(r.batch)}]` : ''}`)
  }
  out.push(
    g.lacking.length
      ? `Lacking a "${STAGE_CHECK_HEADING}" comment (${g.lacking.length}): ${g.lacking.map(r => `#${r.pr}`).join(' ')}`
      : `Every user-facing pull request in the range has a "${STAGE_CHECK_HEADING}" comment.`
  )
  if (g.notPassed.length) out.push(`Stage check reported FAIL or PARTIAL (${g.notPassed.length}): ${g.notPassed.map(r => `#${r.pr} ${checkText(r)}`).join(', ')}`)
  if (g.notPassedBatches.length) out.push(`Stage check of a whole batch reported FAIL or PARTIAL (${g.notPassedBatches.length}): ${g.notPassedBatches.map(b => `${batchName(b.batch)} ${CHECK_LABEL[b.check]}`).join(', ')}`)
  const pushed = g.direct.filter(r => !r.batch)
  const inBatch = g.direct.filter(r => r.batch)
  if (pushed.length) out.push(`Commits on main's first-parent line that name no pull request (check by hand): ${pushed.map(r => r.sha.slice(0, 9)).join(' ')}`)
  if (inBatch.length) out.push(`Commits in a batch that belong to no pull request (check by hand): ${inBatch.map(r => `${r.sha.slice(0, 9)} in ${batchName(r.batch!)}`).join(', ')}`)
  return out.join('\n')
}
