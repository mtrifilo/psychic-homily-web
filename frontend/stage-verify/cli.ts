/**
 * stage-verify: look at the product on stage (or a local dispatch stack) as a
 * visitor, the stage test user or the stage test admin, and keep the proof.
 * The manual is .claude/skills/psy-stage-verify/SKILL.md.
 *
 * Run from frontend/ with Bun: `bun stage-verify/cli.ts --help` prints every
 * command and option (USAGE in commands.ts).
 */

// Playwright's debug logs go straight to stderr (or DEBUG_FILE), past the
// driver's redaction, and quote navigated URLs (a sign-in link) and cookies.
// Any DEBUG value can enable them (DEBUG=* does), so the variables are
// removed before Playwright is loaded, which is why the commands are imported
// dynamically.
for (const name of ['DEBUG', 'DEBUG_FILE', 'PWDEBUG']) {
  if (process.env[name] !== undefined) {
    delete process.env[name]
    console.error(`stage-verify: ignoring ${name}; debug logs would print secrets`)
  }
}

const { main } = await import('./commands')
process.exit(await main(process.argv.slice(2)))

// A module (for top-level await) with nothing to export.
export {}
