import { join } from 'node:path'
import { USER_FACING } from './coverage'
import type { Entry } from './entry'
import { describeStep, type Step } from './steps'

/**
 * The readable feature map: one page generated from the entries, kept in the
 * skill folder so people and agents can read the map without running
 * anything. A test fails when the committed page differs from what the
 * entries render, so the page never drifts from the data the driver runs.
 */
export const FEATURE_MAP_PATH = join(__dirname, '..', '..', '.claude', 'skills', 'psy-stage-verify', 'feature-map.md')

function code(s: string): string {
  return '`' + s.replace(/`/g, "'") + '`'
}

function stepLines(steps: readonly Step[], numbered: boolean): string[] {
  return steps.map((s, i) => `${numbered ? `${i + 1}.` : '-'} ${code(describeStep(s))}`)
}

function area(entry: Entry): string {
  return entry.name.split('.')[0]
}

function renderEntry(e: Entry): string[] {
  const refused = e.refusedFor.flatMap(g => g.roles)
  const facts = [
    code(e.name),
    `roles: ${e.roles.join(', ')}`,
    refused.length ? `refused for: ${refused.join(', ')}` : null,
    `seed: ${e.seed ? code(e.seed) : 'none'}`,
    `widths: ${e.viewports ? e.viewports.join(', ') + ' only' : '1440, 390'}`,
  ].filter(Boolean)
  const out = [`### ${e.title}`, '', facts.join(' · '), '', '**How to reach it**', '', ...stepLines(e.reach, true), '', '**What is checked** (every role, theme and width)', '', ...stepLines(e.checks, false)]
  for (const t of e.transitions) {
    out.push('', `**Transition ${code(t.name)}** (after reaching it; once, first theme, ${t.viewport ?? 'first width'})`, '', ...stepLines(t.steps, true))
  }
  for (const g of e.refusedFor) {
    out.push('', `**Refused for ${g.roles.join(', ')}**${g.viewport ? ` (at ${g.viewport})` : ''}`, '', ...stepLines(g.steps, true))
  }
  out.push('', `**Covers** ${e.covers.map(code).join(', ')}`)
  if (e.notes) out.push('', `Notes: ${e.notes}`)
  return out
}

export function renderFeatureMap(entries: readonly Entry[]): string {
  const areas = [...new Set(entries.map(area))].sort()
  const out = [
    '# Feature map',
    '',
    'Generated from `frontend/stage-verify/features/*.json` by `cd frontend && bun stage-verify/cli.ts map`. Do not edit this page: change the entries and run `map` again (a unit test fails while the two differ). The manual is `SKILL.md` in this folder.',
    '',
    `${entries.length} features in ${areas.length} areas. Run one with \`bun stage-verify/cli.ts entry <name> --target stage --out <dir>\`; \`affected\` lists the entries a set of changed paths calls for.`,
    '',
    'Each step is written the way the driver reports it. `{seed.<key>}` is a value from the seed scenario\'s result line, filled in when the entry runs.',
  ]
  for (const a of areas) {
    out.push('', `## ${a}`)
    for (const e of entries.filter(x => area(x) === a)) out.push('', ...renderEntry(e))
  }
  out.push(
    '',
    '## Which changes are user-facing',
    '',
    'A pull request is user-facing, and gets a stage check after it merges, when it changes at least one path that matches an included glob and no excluded one. Only those paths select entries.',
    '',
    '| Included | Why |',
    '| --- | --- |',
    ...USER_FACING.include.map(r => `| ${code(r.glob)} | ${r.why} |`),
    '',
    '| Excluded | Why |',
    '| --- | --- |',
    ...USER_FACING.exclude.map(r => `| ${code(r.glob)} | ${r.why} |`),
    '',
    'Deliberately not counted:',
    '',
    ...USER_FACING.leftOut.map(r => `- ${code(r.paths)}: ${r.why}.`)
  )
  return out.join('\n') + '\n'
}
