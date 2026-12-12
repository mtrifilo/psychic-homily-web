/**
 * The driver refused to do what it was asked (a forbidden target, a bad
 * argument, a missing secret). The CLI exits 2 for a refusal and 1 for a
 * failed check, so a caller can tell "the page is wrong" from "the run never
 * started". A refusal's message must never contain a secret.
 */
export class Refusal extends Error {
  constructor(message: string) {
    super(message)
    this.name = 'Refusal'
  }
}
