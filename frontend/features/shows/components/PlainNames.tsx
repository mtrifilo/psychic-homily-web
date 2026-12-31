import type { ReactNode } from 'react'
import { cn } from '@/lib/utils'
import type { BillAct, PlainName } from '../billView'

/** ` (dance party)` after a name, in the source's words. Nothing when unstated. */
export function KindNote({
  kind,
  className,
}: {
  kind: string | null
  className?: string
}) {
  if (!kind) return null
  return (
    <>
      {' '}
      <span
        className={cn(
          'text-xs font-normal tracking-normal text-muted-foreground [overflow-wrap:anywhere]',
          className
        )}
      >
        ({kind})
      </span>
    </>
  )
}

/** A performer without an artist page: plain text, never a link. */
export function PlainActName({
  act,
  kindClassName,
}: {
  act: PlainName
  kindClassName?: string
}) {
  return (
    <>
      <span>{act.name}</span>
      <KindNote kind={act.kind} className={kindClassName} />
    </>
  )
}

/** Acts in one run: artists as the caller draws them, text-only names plain. */
export function ActRun<T extends { id?: number; name: string }>({
  acts,
  separator = ', ',
  renderArtist,
}: {
  acts: BillAct<T>[]
  separator?: ReactNode
  renderArtist: (artist: T) => ReactNode
}) {
  return (
    <>
      {acts.map((act, index) => (
        <span
          key={act.artist ? (act.artist.id ?? act.artist.name) : `plain-${index}`}
        >
          {index > 0 && separator}
          {act.artist ? (
            renderArtist(act.artist)
          ) : (
            <PlainActName act={act.plain} />
          )}
        </span>
      ))}
    </>
  )
}

/** A bill without an artist on one line: `Emo Night w/ DJ Bemo Rouge`. */
export function PlainLedBill({
  lead,
  support,
}: {
  lead: PlainName
  support: BillAct<unknown>[]
}) {
  const names = support.flatMap(act => (act.plain ? [act.plain] : []))
  return (
    <>
      <PlainActName act={lead} />
      {names.length > 0 && (
        <>
          {/* Outside the span: accessible-name computation trims each node. */}
          {' '}
          <span className="font-normal text-muted-foreground">
            w/{' '}
            {names.map((act, index) => (
              <span key={index}>
                {index > 0 && ', '}
                <PlainActName act={act} />
              </span>
            ))}
          </span>
        </>
      )}
    </>
  )
}
