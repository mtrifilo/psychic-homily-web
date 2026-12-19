/**
 * The tab's record that a `settle` intro or a `rig` chase has started. Every
 * settle and rig mark shares it (the bar mark and the nameplate are one mark
 * at two breakpoints), so later arrivals in the tab paint the resting frame at
 * once. Its own module so the wordmark and the rig code it loads on demand
 * read one record without either importing the other.
 */

/** sessionStorage key: present once an intro or chase has started in this tab. */
export const SETTLE_INTRO_PLAYED_KEY = 'ph-wordmark-intro-played'

export function settleIntroPlayed(): boolean {
  try {
    return window.sessionStorage.getItem(SETTLE_INTRO_PLAYED_KEY) !== null
  } catch {
    return false
  }
}

/** Records that this tab has played the `settle` or `rig` intro, so later
 *  fields in the tab skip it. */
export function recordSettleIntroPlayed(): void {
  try {
    window.sessionStorage.setItem(SETTLE_INTRO_PLAYED_KEY, '1')
  } catch {
    // Storage unavailable: the intro plays on every arrival.
  }
}

/** Lets the next `settle` or `rig` field built in this tab play its intro
 *  (Hero Lab's replay control). */
export function forgetSettleIntroPlayed(): void {
  try {
    window.sessionStorage.removeItem(SETTLE_INTRO_PLAYED_KEY)
  } catch {
    // Storage unavailable: nothing was recorded.
  }
}
