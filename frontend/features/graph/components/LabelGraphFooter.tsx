/**
 * The strip under a label's own graph: when the map it was cut from was
 * built, and what the graph holds.
 */

import { formatLastMapped } from '../graphWeek'
import { labelGraphTally, type LabelGraph } from '../labelGraph'

export function LabelGraphFooter({ graph, lastMapped }: { graph: LabelGraph; lastMapped: Date }) {
  // Through `formatLastMapped`, as the whole map's footer does, so the two
  // name the same day for the same snapshot.
  const lastMappedText = formatLastMapped(lastMapped)
  return (
    <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1 border-t border-border/50 px-4 py-2.5 text-xs text-muted-foreground">
      <span>Mapped nightly{lastMappedText ? ` · Last mapped ${lastMappedText}` : ''}</span>
      <span>{labelGraphTally(graph)}</span>
    </div>
  )
}
