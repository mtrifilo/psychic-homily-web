import { describe, expect, it } from 'vitest'
import { PHASE_DEVELOPMENT_SERVER } from 'next/constants'
import nextConfigForPhase from './next.config'

/**
 * `next dev` creates AGENTS.md at the project root, and restores it when
 * removed, unless both switches are off. Either one left on brings the file
 * back.
 */
describe('the next dev agent files', () => {
  it('turns off both the agent rules and the upgrade instructions', () => {
    const config = nextConfigForPhase(PHASE_DEVELOPMENT_SERVER)
    expect(config.agentRules).toBe(false)
    expect(config.experimental?.agentUpgrade).toBe(false)
  })
})
