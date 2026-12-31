import { useLayoutEffect, useRef } from 'react'
import { focusListRow } from './focusListRow'

/**
 * Takes a keyboard user from the control that asked for more rows to the first
 * row it brought. Call `markRequest` on the press, put `listRef` on the element
 * whose children are the rows and `controlsRef` around the control. The first
 * new row is the one after those counted now, unless the press names another.
 */
export function useFocusNewRows<List extends HTMLElement>(rowCount: number) {
  const listRef = useRef<List>(null)
  const controlsRef = useRef<HTMLDivElement>(null)
  // Where the rows the visitor asked for will start, until they arrive.
  const rowsBeforeRequest = useRef<number | null>(null)

  useLayoutEffect(() => {
    const firstNew = rowsBeforeRequest.current
    if (firstNew === null || rowCount <= firstNew) return
    rowsBeforeRequest.current = null
    // A visitor who moved on while the rows loaded keeps their place.
    const active = document.activeElement
    if (active && active !== document.body && !controlsRef.current?.contains(active)) return
    focusListRow(listRef.current, firstNew)
  }, [rowCount])

  const markRequest = (firstNew: number = rowCount) => {
    rowsBeforeRequest.current = firstNew
  }

  return { listRef, controlsRef, markRequest }
}
