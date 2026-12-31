'use client'

import { useEffect, useRef, useState } from 'react'
import { SHOW_ALL_LINK_CLASS } from '@/components/shared/showAllLink'
import { replayOnHydrate } from '@/lib/hydration/clickReplay'
import { cn } from '@/lib/utils'

/**
 * Characters two lines hold on a common phone. Only the first guess, so the
 * server HTML has the control where it is most likely needed; the browser then
 * measures.
 */
const TWO_LINES_OF_CHARACTERS = 100

function probablyCut(text: string): boolean {
  return text.length > TWO_LINES_OF_CHARACTERS || text.split('\n').length > 2
}

/**
 * The label's description cut to two lines, with "Read more" to open it in
 * place. No control when two lines hold it all.
 */
export function LabelDescription({ text }: { text: string }) {
  const [open, setOpen] = useState(false)
  const [isCut, setIsCut] = useState(() => probablyCut(text))
  const paragraph = useRef<HTMLParagraphElement>(null)

  // An open text has no cut to measure, so the last answer stands meanwhile.
  useEffect(() => {
    const node = paragraph.current
    if (!node || open) return
    const measure = () => {
      // Zero wide is a copy the viewport does not show.
      if (node.clientWidth > 0) setIsCut(node.scrollHeight > node.clientHeight + 1)
    }
    measure()
    const observer = new ResizeObserver(measure)
    observer.observe(node)
    return () => observer.disconnect()
  }, [open, text])

  return (
    <div>
      <p
        ref={paragraph}
        className={cn(
          'whitespace-pre-line break-words text-sm leading-5 text-muted-foreground',
          !open && 'line-clamp-2'
        )}
      >
        {text}
      </p>
      {(isCut || open) && (
        <button
          {...replayOnHydrate}
          type="button"
          aria-expanded={open}
          onClick={() => setOpen(!open)}
          className={cn(SHOW_ALL_LINK_CLASS, 'mt-0.5 text-[13px]')}
        >
          {open ? 'Show less' : 'Read more'}
        </button>
      )}
    </div>
  )
}
