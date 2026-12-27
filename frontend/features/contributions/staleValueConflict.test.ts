import { describe, it, expect } from 'vitest'
import { staleFieldCurrentValue, STALE_VALUE_CODE } from './staleValueConflict'
import { stubStaleValueConflict } from '@/test/staleValueConflictFixture'
import { ApiError } from '@/lib/errors'

/**
 * A 409 whose detail carries an arbitrary `value`, for the rows that are about
 * a payload the shared fixture cannot produce.
 */
function conflictWithValue(value: unknown): ApiError {
  return new ApiError('This field has changed', {
    status: 409,
    details: [{ message: 'This field has changed', value }],
  })
}

describe('staleFieldCurrentValue', () => {
  it('reads the named field from a stale-value 409', () => {
    const error = stubStaleValueConflict({ description: 'Mesa emo, formed 1993.' })
    expect(staleFieldCurrentValue(error, 'description')).toBe('Mesa emo, formed 1993.')
  })

  it('reads an empty current value as the value it is, not as absence', () => {
    const error = stubStaleValueConflict({ description: '' })
    expect(staleFieldCurrentValue(error, 'description')).toBe('')
  })

  it('reports nothing for a field the refusal did not name', () => {
    const error = stubStaleValueConflict({ name: 'Other' })
    expect(staleFieldCurrentValue(error, 'description')).toBeUndefined()
  })

  // A duplicate queued edit is also a 409 and carries no values, so the status
  // alone cannot decide this.
  it('reports nothing for a 409 that is not a stale-value conflict', () => {
    const message = 'you already have a pending edit for this entity'
    const duplicate = new ApiError(message, { status: 409, details: { detail: message } })
    expect(staleFieldCurrentValue(duplicate, 'description')).toBeUndefined()
  })

  it('reports nothing for a detail carrying a different code', () => {
    const error = conflictWithValue({
      code: 'COLLECTION_LIMIT',
      current_values: { description: 'not this one' },
    })
    expect(staleFieldCurrentValue(error, 'description')).toBeUndefined()
  })

  it('reports nothing for a non-string current value', () => {
    const error = stubStaleValueConflict({ capacity: 550 })
    expect(staleFieldCurrentValue(error, 'capacity')).toBeUndefined()
  })

  it('reports nothing for a non-409 error, a plain error, or a non-object', () => {
    const notFound = new ApiError('gone', {
      status: 404,
      details: [{ value: { code: STALE_VALUE_CODE, current_values: { description: 'x' } } }],
    })
    expect(staleFieldCurrentValue(notFound, 'description')).toBeUndefined()
    expect(staleFieldCurrentValue(new Error('boom'), 'description')).toBeUndefined()
    expect(staleFieldCurrentValue(null, 'description')).toBeUndefined()
    expect(staleFieldCurrentValue('nope', 'description')).toBeUndefined()
  })
})
