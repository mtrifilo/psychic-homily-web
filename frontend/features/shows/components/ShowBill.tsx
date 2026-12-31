import Link from 'next/link'
import type { ReactNode } from 'react'
import { Badge } from '@/components/ui/badge'
import { cn } from '@/lib/utils'
import {
  ENTITY_LINK_CLASS,
  type EntityLinkTier,
} from '@/components/shared/entityLink'
import { EN_DASH } from '../showArchive'
import { billView, type NamedShow } from '../billView'
import { KindNote, PlainActName } from './PlainNames'

/** Stands in for a bill nobody has recorded. */
const ABSENT = EN_DASH

/**
 * The bill fields a dense show row renders.
 *
 * `set_type` and `is_headliner` are optional because not every endpoint serves
 * them: the artist-shows payload carries only id/slug/name, and `splitBill`
 * then reads the list in the order the API returned it, which is bill position
 * (`show_artists.position ASC`). That is the flyer reading, and the same answer
 * the flags would give for a correctly ordered bill.
 */
export interface ShowBillArtist {
  id: number
  slug: string
  name: string
  set_type?: string | null
  is_headliner?: boolean | null
}

function ArtistLink({
  artist,
  className,
}: {
  artist: ShowBillArtist
  className?: string
}) {
  // Unlinked without a slug. It is nullable in the DB and the API sends "" for
  // a missing one, and `/artists/` is not a 404 — it is the artists INDEX, so
  // an unguarded link would quietly take the reader off the page they are on
  // rather than failing visibly.
  if (!artist.slug) return <span className={className}>{artist.name}</span>
  return (
    <Link href={`/artists/${artist.slug}`} className={className}>
      {artist.name}
    </Link>
  )
}

export interface ShowBillProps
  extends Pick<NamedShow<ShowBillArtist>, 'title' | 'night_kind' | 'text_acts'> {
  /**
   * `title`, `night_kind` and `text_acts` name a show with no artist, and add
   * the text-only names to a bill that has one. A caller whose payload does not
   * carry them omits them.
   */
  artists: ShowBillArtist[]
  /** Struck through, and suppresses the sold-out badge. */
  isCancelled: boolean
  isSoldOut: boolean
  /**
   * Rendered between the bill and the status badges, as an item of the bill's
   * `flex flex-wrap` row, so a caller may move it with flex `order` and
   * `basis` (the artist table puts it on its own last line below `sm`). The
   * artist archive puts the venue and city here, because its rows span venues;
   * the venue table puts a row's New tag here.
   */
  afterBill?: ReactNode
  /**
   * `'restrained'` gives every artist name the site's restrained entity-link
   * treatment (`ENTITY_LINK_CLASS.restrained`). Omitted, the names keep this
   * cell's own hover styling.
   */
  linkTreatment?: Extract<EntityLinkTier, 'restrained'>
}

/**
 * Who played, in one dense table cell: the acts at the top in the foreground,
 * everyone under them as "w/ …", and the show's status as badges.
 *
 * Shared by the venue and artist archives (PSY-1753, PSY-1754) so "who
 * headlines this show" and "how a cancelled date reads" have one answer across
 * both, rather than two implementations that drift the first time either is
 * restyled.
 */
export function ShowBill({
  title,
  night_kind,
  text_acts,
  artists,
  isCancelled,
  isSoldOut,
  afterBill,
  linkTreatment,
}: ShowBillProps) {
  const { headliners, plainLead, support } = billView({
    title,
    night_kind,
    text_acts,
    artists,
  })
  const hasLead = plainLead !== null || headliners.length > 0
  const restrained =
    linkTreatment === 'restrained' ? ENTITY_LINK_CLASS.restrained : undefined

  return (
    /* The badges sit OUTSIDE the bill branch on purpose. A show can reach this
       cell with nothing to name it, and then the status is the only thing the
       row has to say. */
    <span className="flex flex-wrap items-baseline gap-x-1.5 gap-y-1">
      {hasLead ? (
        <>
          <span
            className={cn(
              'font-medium text-foreground',
              isCancelled && 'line-through'
            )}
          >
            {plainLead?.name}
            {headliners.map((artist, index) => (
              <span key={artist.id}>
                {index > 0 && ', '}
                <ArtistLink
                  artist={artist}
                  className={restrained ?? 'hover:text-link hover:underline'}
                />
              </span>
            ))}
            {plainLead && <KindNote kind={plainLead.kind} />}
          </span>
          {support.length > 0 && (
            <span className="text-muted-foreground">
              w/{' '}
              {support.map(({ artist, plain }, index) => (
                <span key={artist ? artist.id : `plain-${index}`}>
                  {index > 0 && ', '}
                  {plain ? (
                    <PlainActName act={plain} />
                  ) : (
                    <ArtistLink
                      artist={artist}
                      className={
                        restrained ?? 'hover:text-foreground hover:underline'
                      }
                    />
                  )}
                </span>
              ))}
            </span>
          )}
        </>
      ) : (
        <span className="text-muted-foreground">{ABSENT}</span>
      )}
      {afterBill}
      {isCancelled && (
        <Badge variant="destructive">
          CANCELLED
        </Badge>
      )}
      {/* A cancelled show's ticket status is moot, and two badges on one row
          read as two separate facts about a show that is not happening. */}
      {!isCancelled && isSoldOut && (
        <Badge variant="outline">
          SOLD OUT
        </Badge>
      )}
    </span>
  )
}
