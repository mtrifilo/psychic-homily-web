'use client'

/**
 * The heading block of a label's own graph: the label's card, with its type,
 * name and home, and the count line saying how much of its roster the graph
 * shows.
 *
 * The count on the map comes from the graph; the roster size comes from the
 * label's own record, which loads separately. While its first read is in
 * flight the card shows its loading row; once that read fails, retries or is
 * paused offline, the line states the map's count alone.
 */

import type { Ref } from 'react'

import { EntityContextPanel } from '@/components/graph/EntityContextPanel'
import { useLabel } from '@/features/labels/hooks/useLabels'

import { labelGraphCountLine, type LabelGraph } from '../labelGraph'

export interface LabelGraphHeadingProps {
  graph: LabelGraph
  onClose: () => void
  className?: string
  panelRef?: Ref<HTMLElement>
}

export function LabelGraphHeading({ graph, onClose, className, panelRef }: LabelGraphHeadingProps) {
  const { hub, artists } = graph
  const labelQuery = useLabel({ idOrSlug: hub.slug })
  const isRosterLoading =
    labelQuery.isPending && labelQuery.failureCount === 0 && labelQuery.fetchStatus !== 'paused'

  return (
    <EntityContextPanel
      className={className}
      entityType="label"
      name={hub.name}
      slug={hub.slug}
      meta={hub.homeCaption}
      primary={
        isRosterLoading
          ? null
          : {
              kind: 'emphasis',
              text: labelGraphCountLine(artists.length, labelQuery.data?.artist_count),
            }
      }
      isLoading={isRosterLoading}
      onClose={onClose}
      panelRef={panelRef}
    />
  )
}
