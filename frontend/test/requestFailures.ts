/**
 * The failures `apiRequest` rethrows as they are, because no response arrived:
 * neither carries a status or any other response field.
 */
export const NO_ANSWER_FAILURES: [label: string, error: Error][] = [
  ['a network failure', new TypeError('Failed to fetch')],
  ['an abort', new DOMException('The operation was aborted.', 'AbortError')],
]
