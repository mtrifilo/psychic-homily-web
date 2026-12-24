/**
 * Whether the person has done anything in this tab today.
 *
 * The profile query re-reads itself with nobody there: a tab left on screen
 * polls it (`SessionRenewal`), and a failed read is retried when the network
 * comes back. The backend counts a profile read as the account's visit that
 * day, so those reads have to say they are not one.
 *
 * "Today" is the UTC day, because that is the day the backend records. Input
 * from before midnight UTC says nothing about the day after it.
 *
 * Known gap: this only answers a profile read that happens anyway; input does
 * not cause one. Someone who comes back to a tab left open, stays on pages that
 * do not re-read the profile and leaves before the next poll is not counted
 * that day.
 */

const DAY_MS = 24 * 60 * 60 * 1000

/** Input only a person makes. Focus and visibility are left out: a computer
 *  waking up changes both with nobody looking. */
const INPUT_EVENTS = ['pointerdown', 'keydown', 'wheel'] as const

// Loading the page is the first sign of the person, before any input.
let lastSeenAt = Date.now()

function notePerson(event: Event) {
  if (event.isTrusted) lastSeenAt = Date.now()
}

/** Starts noting the person's input in this tab. Returns the way to stop. */
export function trackPersonPresence(): () => void {
  const options = { capture: true, passive: true }
  for (const type of INPUT_EVENTS) window.addEventListener(type, notePerson, options)
  return () => {
    for (const type of INPUT_EVENTS) window.removeEventListener(type, notePerson, options)
  }
}

export function personSeenToday(): boolean {
  return Math.floor(lastSeenAt / DAY_MS) === Math.floor(Date.now() / DAY_MS)
}
