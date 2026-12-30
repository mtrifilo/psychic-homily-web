'use client'

import { Fragment, useCallback, useRef, useState } from 'react'
import Link from 'next/link'
import { ENTITY_LINK_CLASS } from '@/components/shared/entityLink'
import { SectionHeader } from '@/components/shared/SectionHeader'
import { SHOW_ALL_LINK_CLASS } from '@/components/shared/showAllLink'
import { replayOnHydrate } from '@/lib/hydration/clickReplay'
import { pluralize } from '@/lib/pagedList'
import { cn } from '@/lib/utils'
import { LABEL_MATES_SUMMARY_ROWS, sharedArtistsLine } from '../labelPage'
import type { LabelMate } from '../types'

/**
 * One value on a profile line: a tag, a city, a station. With no `href` there is
 * no page to open, and it prints as text.
 */
export interface LabelProfileValue {
  key: string | number
  name: string
  href?: string
}

/** One profile line: "Sound", "Artists based in", "Heard on". */
export interface LabelProfileFact {
  label: string
  values: LabelProfileValue[]
}

/** The profile lines that have something to say, in the order given. */
export function presentFacts(facts: LabelProfileFact[]): LabelProfileFact[] {
  return facts.filter(fact => fact.values.length > 0)
}

function FactValues({ values }: { values: LabelProfileValue[] }) {
  return (
    <>
      {values.map((value, index) => (
        <Fragment key={value.key}>
          {index > 0 && <span className="text-muted-foreground">{' · '}</span>}
          {value.href ? (
            <Link
              href={value.href}
              className="underline underline-offset-2 transition-colors hover:text-link"
            >
              {value.name}
            </Link>
          ) : (
            value.name
          )}
        </Fragment>
      ))}
    </>
  )
}

/**
 * The label's profile lines.
 *
 * `strip` is the phone's block under the header: label and values side by side
 * between two rules. `column` is the desktop About column: each label over its
 * values. Each line shows only when it has values, and with none the block
 * renders nothing.
 */
export function LabelProfileFacts({
  facts,
  layout,
  className,
}: {
  facts: LabelProfileFact[]
  layout: 'strip' | 'column'
  className?: string
}) {
  const present = presentFacts(facts)
  if (present.length === 0) return null

  if (layout === 'strip') {
    return (
      <dl
        className={cn(
          'grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-1 border-y border-border/50 py-3 text-[13px]',
          className
        )}
      >
        {present.map(fact => (
          <Fragment key={fact.label}>
            <dt className="text-xs leading-[18px] text-muted-foreground">{fact.label}</dt>
            <dd>
              <FactValues values={fact.values} />
            </dd>
          </Fragment>
        ))}
      </dl>
    )
  }

  return (
    <dl className={cn('space-y-2', className)}>
      {present.map(fact => (
        <div key={fact.label}>
          <dt className="text-xs text-muted-foreground">{fact.label}</dt>
          <dd className="mt-0.5 text-[13px]">
            <FactValues values={fact.values} />
          </dd>
        </div>
      ))}
    </dl>
  )
}

/**
 * "Labels that share artists": the first few in place and the rest behind "Show
 * all". Hidden when there are none.
 *
 * `total` counts every such label; the read stops at its own cap, so when the
 * total is larger the control and the opened list both say how many show.
 *
 * Opening the list removes the control, so focus moves to the first label it
 * revealed, as that row mounts. The click asks for the move and the row uses the
 * request up: a page kept mounted attaches its refs again each time the visitor
 * comes back, and must not take focus then.
 */
export function LabelMates({ mates, total, className }: { mates: LabelMate[]; total: number; className?: string }) {
  const [expanded, setExpanded] = useState(false)
  const focusRequested = useRef(false)
  const focusFirstRevealed = useCallback((node: HTMLAnchorElement | null) => {
    if (!node || !focusRequested.current) return
    focusRequested.current = false
    node.focus()
  }, [])
  if (mates.length === 0) return null
  const rows = expanded ? mates : mates.slice(0, LABEL_MATES_SUMMARY_ROWS)
  const opened = mates.length.toLocaleString('en-US')
  const all = total.toLocaleString('en-US')
  const open = () => {
    focusRequested.current = true
    setExpanded(true)
  }
  return (
    <section className={className} data-testid="label-mates">
      <SectionHeader title="Labels that share artists" count={total} as="h2" size="md" />
      <ul>
        {rows.map((mate, index) => (
          <li key={mate.id} className="border-b border-border/50 py-2">
            <div className="flex items-baseline justify-between gap-3">
              <Link
                ref={index === LABEL_MATES_SUMMARY_ROWS ? focusFirstRevealed : undefined}
                href={`/labels/${mate.slug || mate.id}`}
                className={cn('min-w-0 text-sm font-medium', ENTITY_LINK_CLASS.restrained)}
              >
                {mate.name}
              </Link>
              <span className="shrink-0 font-data text-[13px] text-muted-foreground tabular-nums">
                {pluralize(mate.shared_artist_count, 'artist', 'artists')}
              </span>
            </div>
            <p className="text-[13px] text-muted-foreground">
              {sharedArtistsLine(mate.shared_artist_names ?? [], mate.shared_artist_count)}
            </p>
          </li>
        ))}
      </ul>
      {!expanded && mates.length > rows.length && (
        <button {...replayOnHydrate} type="button" onClick={open} className={cn('mt-2', SHOW_ALL_LINK_CLASS)}>
          {total > mates.length ? `Show ${opened} of ${all} →` : `Show all ${all} →`}
        </button>
      )}
      {expanded && total > mates.length && (
        <p className="mt-2 font-data text-xs text-muted-foreground">
          Showing {opened} of {all} labels
        </p>
      )}
    </section>
  )
}
