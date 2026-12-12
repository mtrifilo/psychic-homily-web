/**
 * stage-verify: look at the product on stage (or a local dispatch stack) as a
 * visitor, the stage test user or the stage test admin, and keep the proof.
 * The manual is .claude/skills/psy-stage-verify/SKILL.md.
 *
 * Run from frontend/ with Bun:
 *
 *   bun stage-verify/cli.ts shoot    --target stage --role visitor --path /venues --out /abs/dir
 *   bun stage-verify/cli.ts steps    --target stage --role user --file /abs/steps.json --out /abs/dir
 *   bun stage-verify/cli.ts entry    <name> --target stage [--role user] --out /abs/dir
 *   bun stage-verify/cli.ts validate
 *   bun stage-verify/cli.ts list
 */
import { main } from './commands'

process.exit(await main(process.argv.slice(2)))
