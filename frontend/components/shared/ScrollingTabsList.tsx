'use client'

import { useEffect, useRef, type ReactNode } from 'react'
import { TabsList } from '@/components/ui/tabs'
import { useTrailingOverflow } from '@/lib/hooks/common/useTrailingOverflow'
import { cn } from '@/lib/utils'

// Fades the strip's last TAB_STRIP_FADE_WIDTH_PX while tabs remain past its
// right edge. A mask fades the tabs themselves, so it needs no colour token,
// works on any background, and leaves every tab's hit area intact. The class
// stays a literal for Tailwind's scanner, so its width must match the
// constant.
const TAB_STRIP_FADE_WIDTH_PX = 48
const TAB_STRIP_TRAILING_FADE =
  '[mask-image:linear-gradient(to_right,black_calc(100%_-_48px),transparent)]'

interface ScrollingTabsListProps {
  /** The selected tab's value; the strip scrolls to it when this changes. */
  activeTab: string
  /** Changes whenever tab labels change width, to realign the selected tab. */
  labelSignature?: string
  /** Classes for the wrapper, which carries the strip's bottom rule. */
  className?: string
  /** Classes for the tab row itself. */
  listClassName?: string
  /**
   * TabsTriggers. Their count must stay fixed while mounted, because overflow
   * is tracked only for the tabs present at mount: a strip that gains or loses
   * a tab needs a `key` that changes with it.
   */
  children: ReactNode
}

/**
 * An underline tab row that scrolls inside itself when its tabs are wider than
 * the screen. A row that does not contain its overflow widens the whole page
 * on a phone, and everything fixed to the viewport (sheets, the bottom tab
 * bar) is then laid out at that width and runs off the screen.
 *
 * The bottom rule lives on the wrapper, outside the mask, so it runs the full
 * width while the tabs above it fade.
 */
export function ScrollingTabsList({
  activeTab,
  labelSignature,
  className,
  listClassName,
  children,
}: ScrollingTabsListProps) {
  const tabListRef = useRef<HTMLDivElement | null>(null)
  const hasTrailingOverflow = useTrailingOverflow(tabListRef)

  // A deep-linked trailing tab can begin outside the mobile scroll viewport.
  // Move only the horizontal tab scroller so page scroll restoration is intact.
  useEffect(() => {
    const tabList = tabListRef.current
    const activeTrigger = tabList?.querySelector('[role="tab"][data-state="active"]')
    if (!tabList || !activeTrigger) return

    const listBounds = tabList.getBoundingClientRect()
    const triggerBounds = activeTrigger.getBoundingClientRect()
    // While the strip overflows, an active tab under the trailing fade reads
    // as cut off, so it clears the fade; scrollTo clamps at the scroll end,
    // where the fade is gone.
    const fadeReserve =
      tabList.scrollWidth > tabList.clientWidth ? TAB_STRIP_FADE_WIDTH_PX : 0
    let left = tabList.scrollLeft

    if (triggerBounds.left < listBounds.left) {
      left -= listBounds.left - triggerBounds.left
    } else if (triggerBounds.right > listBounds.right - fadeReserve) {
      left += triggerBounds.right - listBounds.right + fadeReserve
    } else {
      return
    }

    tabList.scrollTo({ left, behavior: 'instant' })
  }, [activeTab, labelSignature])

  return (
    <div className={cn('border-b', className)}>
      <TabsList
        ref={tabListRef}
        className={cn(
          'h-auto w-full flex-nowrap justify-start gap-1 overflow-x-auto rounded-none bg-transparent p-0',
          hasTrailingOverflow && TAB_STRIP_TRAILING_FADE,
          listClassName
        )}
      >
        {children}
      </TabsList>
    </div>
  )
}
