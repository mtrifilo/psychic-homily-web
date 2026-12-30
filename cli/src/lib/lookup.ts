/**
 * A read that decides what to write failed, so whether the entity exists is
 * unknown. It must never be handled as "not found": the caller fails the item
 * and writes nothing for it.
 */
export class LookupError extends Error {
  constructor(what: string, cause: unknown) {
    const reason = cause instanceof Error ? cause.message : String(cause);
    super(`${what} lookup failed: ${reason}`, { cause });
    this.name = "LookupError";
  }
}

/** Run a lookup so that any failure inside it surfaces as a LookupError naming `what`. */
export async function lookup<T>(what: string, run: () => Promise<T>): Promise<T> {
  try {
    return await run();
  } catch (err) {
    throw new LookupError(what, err);
  }
}

/**
 * The reason to record for an item that could not be planned. Any error
 * counts, not only a LookupError: the item is not written, and the other items
 * still are.
 */
export function lookupFailure(err: unknown): string {
  return err instanceof Error ? err.message : String(err);
}

/**
 * Remember a lookup's answers by the key of what was asked, ignoring case and
 * surrounding space. A name found or not found while planning is then never read again after the
 * first write, when a failure could no longer stop the item. A failure is not
 * remembered: the next item that needs the name asks again.
 */
export function once<T, A = string>(find: (asked: A) => Promise<T>, keyOf: (asked: A) => string = String): (asked: A) => Promise<T> {
  const answers = new Map<string, Promise<T>>();
  return (asked) => {
    const key = keyOf(asked).trim().toLowerCase();
    let answer = answers.get(key);
    if (!answer) {
      answer = find(asked);
      answers.set(key, answer);
      answer.catch(() => answers.delete(key));
    }
    return answer;
  };
}
