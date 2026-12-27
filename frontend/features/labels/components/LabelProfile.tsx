'use client'

import { Fragment } from 'react'
import Link from 'next/link'
import { SectionHeader } from '@/components/shared/SectionHeader'
import { cn } from '@/lib/utils'
import { pluralize } from '../labelPage'

/** One linked value on a profile line: a tag, a city, a station. */
export interface LabelProfileLink {
  key: string | number
  name: string
  href: string
}

/** One profile line: "Sound", "Artists based in", "Heard on". */
export interface LabelProfileFact {
  label: string
  links: LabelProfileLink[]
}

/** The profile lines that have something to say, in the order given. */
export function presentFacts(facts: LabelProfileFact[]): LabelProfileFact[] {
  return facts.filter(fact => fact.links.length > 0)
}

function FactLinks({ links }: { links: LabelProfileLink[] }) {
  return (
    <>
      {links.map((link, index) => (
        <Fragment key={link.key}>
          {index > 0 && <span className="text-muted-foreground">{' · '}</span>}
          <Link
            href={link.href}
            className="underline underline-offset-2 transition-colors hover:text-link"
          >
            {link.name}
          </Link>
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
              <FactLinks links={fact.links} />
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
            <FactLinks links={fact.links} />
          </dd>
        </div>
      ))}
    </dl>
  )
}

/** A label that shares roster artists with this one. */
export interface LabelMate {
  id: number
  slug: string
  name: string
  /** How many artists the two rosters share. */
  sharedCount: number
}

/**
 * "Labels that share artists": hidden when there are none, which is every label
 * until the page has a read that supplies them.
 */
export function LabelMates({ mates }: { mates: LabelMate[] }) {
  if (mates.length === 0) return null
  return (
    <section data-testid="label-mates">
      <SectionHeader title="Labels that share artists" count={mates.length} as="h2" size="md" />
      <ul>
        {mates.map(mate => (
          <li
            key={mate.id}
            className="flex items-baseline justify-between gap-3 border-b border-border/50 py-2 text-sm"
          >
            <Link href={`/labels/${mate.slug}`} className="font-medium underline-offset-2 hover:text-link hover:underline">
              {mate.name}
            </Link>
            <span className="font-data text-[13px] text-muted-foreground">
              {pluralize(mate.sharedCount, 'artist', 'artists')}
            </span>
          </li>
        ))}
      </ul>
    </section>
  )
}
