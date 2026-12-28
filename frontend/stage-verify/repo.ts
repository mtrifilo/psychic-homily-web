import { Refusal } from './refusal'
import { must, type Shell } from './shell'

/**
 * What the repository commands read from git and GitHub. Every argument that
 * reaches git is checked first, so a value can never become an option. A bad
 * argument or a state that rules the command out is a Refusal (exit 2).
 */

const REF = /^[A-Za-z0-9][A-Za-z0-9._/-]*$/
const SHA = /^[0-9a-f]{7,40}$/

/** A range of commits, `A..B`, each side a ref or a commit id. */
export function checkRange(range: string): string {
  const parts = range.split('..')
  if (parts.length !== 2 || !parts.every(p => REF.test(p))) throw new Refusal(`a range is A..B (for example origin/production..origin/main), got ${JSON.stringify(range)}`)
  return range
}

function checkSha(sha: string): string {
  if (!SHA.test(sha)) throw new Refusal(`not a commit id: ${JSON.stringify(sha)}`)
  return sha
}

function lines(text: string): string[] {
  return text.split('\n').map(l => l.trim()).filter(Boolean)
}

/**
 * Every path any commit in the range touched. A rename counts as its old path
 * and its new one, and a deleted path counts, so a page moved or removed is
 * still a change to that page.
 */
export function filesInRange(shell: Shell, range: string, cwd: string): string[] {
  // --diff-merges=first-parent also lists what a merge commit itself changed
  // (a conflict resolved in the merge), which plain log output leaves out.
  return [...new Set(lines(must(shell, 'git', ['log', '--no-renames', '--diff-merges=first-parent', '--name-only', '--format=', checkRange(range)], { cwd })))].sort()
}

/** The paths a merge commit changed against the branch it merged into. */
export function filesOfMerge(shell: Shell, sha: string, cwd: string): string[] {
  checkSha(sha)
  return lines(must(shell, 'git', ['diff', '--no-renames', '--name-only', `${sha}^1`, sha], { cwd })).sort()
}

/** Whether commit a is b or one of b's ancestors. */
export function isAncestor(shell: Shell, a: string, b: string, cwd: string): boolean {
  const r = shell('git', ['merge-base', '--is-ancestor', checkSha(a), checkSha(b)], { cwd })
  if (r.code === 0) return true
  if (r.code === 1) return false
  throw new Error(`git merge-base could not compare ${a.slice(0, 9)} and ${b.slice(0, 9)} (is one of them not fetched?)`)
}

export function headSha(shell: Shell, cwd: string): string {
  return checkSha(must(shell, 'git', ['rev-parse', 'HEAD'], { cwd }).trim())
}

export function hasCommit(shell: Shell, sha: string, cwd: string): boolean {
  return shell('git', ['cat-file', '-e', `${checkSha(sha)}^{commit}`], { cwd }).code === 0
}

export interface MainCommit {
  sha: string
  /** Its parents in git's order: one for a plain or squash commit, two for a merge. */
  parents: string[]
  subject: string
  /** The pull request it merged, read from the subject; null for a direct commit. */
  pr: number | null
}

/** "Merge pull request #2497 from ..." or a squash merge's "Title (#2497)". */
export function prNumberOf(subject: string): number | null {
  const m = /^Merge pull request #(\d+) /.exec(subject) ?? /\(#(\d+)\)$/.exec(subject)
  return m ? Number(m[1]) : null
}

function firstParentLog(shell: Shell, args: readonly string[], cwd: string): MainCommit[] {
  return lines(must(shell, 'git', ['log', '--first-parent', '--format=%H%x09%P%x09%s', ...args], { cwd })).map(line => {
    const [sha, parents, ...rest] = line.split('\t')
    const subject = rest.join('\t')
    return { sha, parents: parents.split(' ').filter(Boolean), subject, pr: prNumberOf(subject) }
  })
}

/** The commits on the range's first-parent line, newest first: one per merge into main. */
export function firstParentCommits(shell: Shell, range: string, cwd: string): MainCommit[] {
  return firstParentLog(shell, [checkRange(range)], cwd)
}

/** A commit main gained, with the batch merge that carried it; null when it is on main's own line. */
export interface BroughtIn extends MainCommit {
  batch: MainCommit | null
}

function isPullRequestMerge(c: MainCommit): boolean {
  return c.parents.length === 2 && /^Merge pull request #\d+ /.test(c.subject)
}

/**
 * What one commit on main's first-parent line brings in: the commits inside
 * it, newest first, when it merged a batch, else the commit itself.
 *
 * A batch is a branch started from main by merging pull requests into it, so
 * the oldest commit on the branch's own first-parent line is a pull request
 * merge. A pull request's branch normally starts with its own work, also when
 * main or a stacked pull request was merged into it later; one that starts
 * with a pull request merge has a batch's shape and is read as one. The
 * branch's name says nothing here. In a batch only a pull request merge names a pull
 * request; any other commit (a conflict fix) belongs to none, whatever number
 * its subject mentions.
 */
export function broughtInBy(shell: Shell, commit: MainCommit, cwd: string): BroughtIn[] {
  const own = [{ ...commit, batch: null }]
  if (commit.parents.length !== 2) return own
  const inside = firstParentCommits(shell, commit.parents.join('..'), cwd)
  const oldest = inside.at(-1)
  if (!oldest || !isPullRequestMerge(oldest)) return own
  return inside.map(c => ({ ...c, pr: isPullRequestMerge(c) ? c.pr : null, batch: commit }))
}

function mainLine(shell: Shell, mainRef: string, cwd: string): string[] {
  if (!REF.test(mainRef)) throw new Refusal(`not a ref: ${JSON.stringify(mainRef)}`)
  return lines(must(shell, 'git', ['rev-list', '--first-parent', '--max-count=500', mainRef], { cwd }))
}

function notOnMain(sha: string, mainRef: string): Refusal {
  return new Refusal(`${sha.slice(0, 9)} is not on ${mainRef}'s first-parent line within 500 commits, nor a pull request in a batch merged there`)
}

/**
 * The commit on main's first-parent line that brought a pull request's merge
 * to main: the merge itself, or the merge of the batch that holds it.
 */
export function mainCommitCarrying(shell: Shell, merge: string, mainRef: string, cwd: string): MainCommit {
  const line = mainLine(shell, mainRef, cwd)
  let sha: string | undefined = checkSha(merge)
  if (!line.includes(sha)) {
    const after = new Set(lines(must(shell, 'git', ['rev-list', '--ancestry-path', `${merge}..${mainRef}`], { cwd })))
    sha = line.filter(c => after.has(c)).at(-1)
  }
  if (!sha) throw notOnMain(merge, mainRef)
  const [carrier] = firstParentLog(shell, ['--max-count=1', sha], cwd)
  if (sha !== merge && !broughtInBy(shell, carrier, cwd).some(c => c.sha === merge && c.pr !== null)) throw notOnMain(merge, mainRef)
  return carrier
}

/**
 * The commits on main's first-parent line from a commit on it to main's tip,
 * newest first. Stage serves one of these once it serves that commit.
 */
export function mainLineSince(shell: Shell, commit: string, mainRef: string, cwd: string): string[] {
  const line = mainLine(shell, mainRef, cwd)
  const at = line.indexOf(checkSha(commit))
  if (at < 0) throw notOnMain(commit, mainRef)
  return line.slice(0, at + 1)
}

/** owner/name of the repository gh is pointed at. */
export function repoSlug(shell: Shell, cwd: string): string {
  const slug = must(shell, 'gh', ['repo', 'view', '--json', 'nameWithOwner', '--jq', '.nameWithOwner'], { cwd }).trim()
  if (!/^[A-Za-z0-9-]+\/[A-Za-z0-9._-]+$/.test(slug)) throw new Refusal('gh did not name the repository')
  return slug
}

export interface MergedPr {
  number: number
  title: string
  url: string
  headRefName: string
  mergeSha: string
  mergedAt: string
}

export function mergedPr(shell: Shell, pr: number, cwd: string): MergedPr {
  const raw = must(shell, 'gh', ['pr', 'view', String(pr), '--json', 'number,title,url,state,headRefName,mergeCommit,mergedAt'], { cwd })
  const v = JSON.parse(raw) as { number: number; title: string; url: string; state: string; headRefName: string; mergeCommit: { oid: string } | null; mergedAt: string | null }
  if (v.state !== 'MERGED' || !v.mergeCommit || !v.mergedAt) throw new Refusal(`pull request #${pr} is ${v.state.toLowerCase()}, not merged`)
  return { number: v.number, title: v.title, url: v.url, headRefName: v.headRefName, mergeSha: checkSha(v.mergeCommit.oid), mergedAt: v.mergedAt }
}

/** The heading a post-merge stage check comment starts with; the promote gate looks for it. */
export const STAGE_CHECK_HEADING = '## Stage check after merge'

/**
 * What a stage check comment reports: its "Result: **X**" line as post-merge
 * writes it, or "unstated" for one written by hand without that line.
 */
export type StageCheck = 'pass' | 'partial' | 'fail' | 'unstated'

// Only people who can merge write evidence; anyone can comment on a public PR.
const TRUSTED_AUTHORS = new Set(['OWNER', 'MEMBER', 'COLLABORATOR'])

export function stageCheckOf(body: string): StageCheck | null {
  const lines = body.split('\n')
  if (!lines.some(line => line.trimEnd() === STAGE_CHECK_HEADING || line.startsWith(`${STAGE_CHECK_HEADING} (`))) return null
  const result = /^Result: \*\*(PASS|PARTIAL|FAIL)\*\*/m.exec(body)
  return result ? (result[1].toLowerCase() as StageCheck) : 'unstated'
}

/**
 * The newest stage check comment on the pull request from a trusted author,
 * or null when there is none. A heading line is the heading alone or the
 * heading followed by a parenthesis (a date), as written by hand.
 */
export function latestStageCheck(shell: Shell, pr: number, cwd: string): StageCheck | null {
  const raw = must(shell, 'gh', ['pr', 'view', String(pr), '--json', 'comments'], { cwd })
  const { comments } = JSON.parse(raw) as { comments: { body: string; authorAssociation?: string }[] }
  let latest: StageCheck | null = null
  for (const c of comments) {
    if (!TRUSTED_AUTHORS.has(c.authorAssociation ?? '')) continue
    latest = stageCheckOf(c.body) ?? latest
  }
  return latest
}
