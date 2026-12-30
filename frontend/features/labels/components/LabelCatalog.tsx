'use client'

import Link from 'next/link'
import { Loader2 } from 'lucide-react'
import { DenseTable } from '@/components/shared/DenseTable'
import { SectionHeader } from '@/components/shared/SectionHeader'
import { SHOW_ALL_LINK_CLASS } from '@/components/shared/showAllLink'
import { ENTITY_LINK_CLASS } from '@/components/shared/entityLink'
import { STACKED_OFF_LINE, stackedTableLayout } from '@/components/shared/stackedTable'
import { getReleaseTypeLabel } from '@/features/releases/types'
import { cn } from '@/lib/utils'
import { useLabelCatalogSummary } from '../hooks/useLabelPage'
import { catalogYear } from '../labelPage'
import type { LabelCatalogRelease } from '../types'

/** Below `sm` a row is the title and year, then the artist and type. */
const LAYOUT = stackedTableLayout('max-sm:grid-cols-[minmax(0,1fr)_auto]')

function ArtistNames({ release }: { release: LabelCatalogRelease }) {
  const artists = release.artists ?? []
  if (artists.length === 0) return null
  return (
    <>
      {artists.map((artist, index) => (
        <span key={artist.id}>
          {index > 0 && ', '}
          {artist.slug ? (
            <Link href={`/artists/${artist.slug}`} className={ENTITY_LINK_CLASS.restrained}>
              {artist.name}
            </Link>
          ) : (
            artist.name
          )}
        </span>
      ))}
    </>
  )
}

function CatalogRow({
  release,
  withCatalogNumber,
}: {
  release: LabelCatalogRelease
  withCatalogNumber: boolean
}) {
  const year = catalogYear(release)
  const type = getReleaseTypeLabel(release.release_type)
  const hasArtists = (release.artists ?? []).length > 0
  return (
    <tr {...LAYOUT.row}>
      <td {...LAYOUT.cell} className="max-sm:col-start-1 max-sm:row-start-1">
        <Link href={`/releases/${release.slug}`} className={ENTITY_LINK_CLASS.restrained}>
          {release.title}
        </Link>
      </td>
      <td
        {...LAYOUT.cell}
        className="text-muted-foreground max-sm:col-start-1 max-sm:row-start-2 max-sm:text-[13px]"
      >
        <ArtistNames release={release} />
        {/* The phone's "artist · type" line; the Type cell carries the type
            for assistive tech. */}
        <span aria-hidden="true" className="sm:hidden">
          {hasArtists ? ' · ' : ''}
          {type}
        </span>
      </td>
      <td
        {...LAYOUT.cell}
        className="text-right font-data text-muted-foreground tabular-nums max-sm:col-start-2 max-sm:row-start-1"
      >
        {year ?? ''}
      </td>
      <td {...LAYOUT.cell} className={cn('text-muted-foreground', STACKED_OFF_LINE)}>
        {type}
      </td>
      {withCatalogNumber && (
        <td {...LAYOUT.cell} className={cn('font-data text-muted-foreground', STACKED_OFF_LINE)}>
          {release.catalog_number ?? ''}
        </td>
      )}
    </tr>
  )
}

interface LabelCatalogProps {
  labelIdOrSlug: string | number
  labelId: number
}

/**
 * The newest ten releases, then a link to the whole catalog on the releases
 * list filtered to this label. The catalog number column shows only when some
 * row on screen has one.
 */
export function LabelCatalog({ labelIdOrSlug, labelId }: LabelCatalogProps) {
  const summary = useLabelCatalogSummary({ labelIdOrSlug })

  if (!summary.data) {
    if (summary.isError) return null
    return (
      <div className="flex justify-center py-6">
        <Loader2 className="h-5 w-5 animate-spin text-muted-foreground" />
      </div>
    )
  }

  const releases = summary.data.releases ?? []
  const total = summary.data.total
  if (releases.length === 0) return null
  const withCatalogNumber = releases.some(release => !!release.catalog_number)

  return (
    <section>
      <SectionHeader title="Catalog" count={total} as="h2" size="md" />
      <DenseTable variant="alternating" aria-label="Catalog" {...LAYOUT.table}>
        <thead {...LAYOUT.head}>
          <tr {...LAYOUT.headRow}>
            <th {...LAYOUT.columnHeader}>Title</th>
            <th {...LAYOUT.columnHeader}>Artist</th>
            <th {...LAYOUT.columnHeader} className="text-right">Year</th>
            <th {...LAYOUT.columnHeader}>Type</th>
            {withCatalogNumber && <th {...LAYOUT.columnHeader}>Cat. No.</th>}
          </tr>
        </thead>
        <tbody {...LAYOUT.body}>
          {releases.map(release => (
            <CatalogRow key={release.id} release={release} withCatalogNumber={withCatalogNumber} />
          ))}
        </tbody>
      </DenseTable>
      {total > releases.length && (
        <Link
          href={`/releases?label_id=${labelId}`}
          className={cn('mt-2 inline-block', SHOW_ALL_LINK_CLASS)}
        >
          Show all {total.toLocaleString('en-US')} releases →
        </Link>
      )}
    </section>
  )
}
