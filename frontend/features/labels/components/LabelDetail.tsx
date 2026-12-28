'use client'

import { Fragment, useMemo, useState, type ReactNode } from 'react'
import Link from 'next/link'
import { useQueryClient } from '@tanstack/react-query'
import { Loader2 } from 'lucide-react'
import { useLabel } from '../hooks/useLabels'
import { useLabelProfile } from '../hooks/useLabelPage'
import {
  EntityDetailLayout,
  EntityDetailContainer,
  EntityHeader,
  SocialLinks,
  FollowButton,
  AddToCollectionButton,
  RevisionHistory,
  BracketLink,
  SectionHeader,
} from '@/components/shared'
import { EntityCollections } from '@/features/collections'
import { CommentThread } from '@/features/comments'
import { discussionsEnabled } from '@/lib/featureSwitches'
import { AddTagDialog, isGenreTagCategory, useEntityTags } from '@/features/tags'
import { NotifyMeButton } from '@/features/notifications'
import { useIsAuthenticated } from '@/features/auth'
import { AttributionLine, EntityEditDrawer, EntitySaveSuccessBanner, ReportEntityDialog, useEntitySaveSuccessBanner } from '@/features/contributions'
import { Button } from '@/components/ui/button'
import { pluralize } from '@/lib/pagedList'
import { queryKeys } from '@/lib/queryClient'
import { refetchAfterMutation } from '@/lib/refetchAfterMutation'
import { hasRenderableSocialLink } from '@/lib/socialLinks'
import {
  getLabelStatusLabel,
  formatLabelLocation,
  type LabelDetail as LabelDetailData,
} from '../types'
import {
  LABEL_ALERT_ACTIVE_LABEL,
  LABEL_ALERT_LABEL,
  LABEL_ALERT_NOUN,
  basedInName,
  missingFactsSentence,
  missingLabelFacts,
} from '../labelPage'
import { LabelPlayer } from './LabelPlayer'
import { LabelUpcoming } from './LabelUpcoming'
import { LabelRoster } from './LabelRoster'
import { LabelCatalog } from './LabelCatalog'
import { LabelMates, LabelProfileFacts, presentFacts, type LabelProfileFact } from './LabelProfile'

/** The Sound line holds at most this many of the label's own tags, the cap the roster's come with. */
const SOUND_TAG_LIMIT = 5

interface LabelDetailProps {
  idOrSlug: string | number
}

/**
 * "City · est. 1994 · Defunct · 12 artists · 48 releases": each part only when
 * it has a value, the status only when it is not Active.
 */
function IdentityLine({ label }: { label: LabelDetailData }) {
  const location = formatLabelLocation(label)
  const parts: ReactNode[] = []
  if (location) parts.push(<span className="text-foreground">{location}</span>)
  if (label.founded_year != null) parts.push(<span>est. {label.founded_year}</span>)
  if (label.status !== 'active') {
    parts.push(<span className="font-medium text-foreground">{getLabelStatusLabel(label.status)}</span>)
  }
  if (label.artist_count > 0) parts.push(<CountPart count={label.artist_count} one="artist" many="artists" />)
  if (label.release_count > 0) parts.push(<CountPart count={label.release_count} one="release" many="releases" />)
  if (parts.length === 0) return null
  return (
    <p className="font-data text-[13px] text-muted-foreground" data-testid="label-identity-line">
      {parts.map((part, index) => (
        <Fragment key={index}>
          {index > 0 && ' · '}
          {part}
        </Fragment>
      ))}
    </p>
  )
}

function CountPart({ count, one, many }: { count: number; one: string; many: string }) {
  const [number, ...words] = pluralize(count, one, many).split(' ')
  return (
    <span>
      <span className="font-medium text-foreground tabular-nums">{number}</span> {words.join(' ')}
    </span>
  )
}

export function LabelDetail({ idOrSlug }: LabelDetailProps) {
  const { data: label, isLoading, error } = useLabel({ idOrSlug })
  const { user, isAuthenticated } = useIsAuthenticated()
  const queryClient = useQueryClient()
  const canEditDirectly = isAuthenticated && (
    user?.is_admin ||
    user?.user_tier === 'trusted_contributor' ||
    user?.user_tier === 'local_ambassador'
  )
  const { data: tagsData } = useEntityTags('label', label?.id ?? 0)
  // Only `data` is read: with the profile missing or failed its lines and the
  // label mates are absent and the rest of the page stands.
  const { data: profile } = useLabelProfile({ labelIdOrSlug: idOrSlug })
  const [isEditing, setIsEditing] = useState(false)
  const [editFocusField, setEditFocusField] = useState<string | undefined>()
  const [addTagDialogOpen, setAddTagDialogOpen] = useState(false)
  const [isReportOpen, setIsReportOpen] = useState(false)
  const saveBanner = useEntitySaveSuccessBanner()

  // The label's own genre tags fill the Sound line, in the server's order: best
  // first, and the same five on every read; without any, the genre tags its
  // roster shares do. Place, crew and catch-all tags say nothing about the
  // sound, so they never land here. The profile sends no roster tags for a label
  // with its own, but a cached profile can predate the label's first tag, so the
  // own tags must win here too.
  const facts: LabelProfileFact[] = useMemo(() => {
    const ownSound = (tagsData?.tags ?? [])
      .filter(tag => isGenreTagCategory(tag.category))
      .slice(0, SOUND_TAG_LIMIT)
    const sound = ownSound.length > 0 ? ownSound : (profile?.sound ?? [])
    return [
      {
        label: 'Sound',
        values: sound.map(tag => ({ key: tag.tag_id, name: tag.name, href: `/tags/${tag.slug}` })),
      },
      {
        label: 'Artists based in',
        // Cities that share a name differ in state, so the two are a key.
        values: (profile?.based_in ?? []).map(place => ({
          key: `${place.city}|${place.state ?? ''}`,
          name: basedInName(place),
          href: place.slug ? `/scenes/${place.slug}` : undefined,
        })),
      },
      {
        label: 'Heard on',
        values: (profile?.heard_on ?? []).map(station => ({
          key: station.station_id,
          name: station.station_name,
          href: `/radio/${station.station_slug}`,
        })),
      },
    ]
  }, [tagsData?.tags, profile])

  if (isLoading) {
    return (
      <div className="flex min-h-[60vh] items-center justify-center">
        <Loader2 className="h-8 w-8 animate-spin text-muted-foreground" />
      </div>
    )
  }

  if (error) {
    const errorMessage =
      error instanceof Error ? error.message : 'Failed to load label'
    const is404 =
      errorMessage.includes('not found') || errorMessage.includes('404')

    return (
      <div className="flex min-h-[60vh] items-center justify-center">
        <div className="text-center">
          <h1 className="text-2xl font-bold mb-2">
            {is404 ? 'Label Not Found' : 'Error Loading Label'}
          </h1>
          <p className="text-muted-foreground mb-4">
            {is404
              ? "The label you're looking for doesn't exist or has been removed."
              : errorMessage}
          </p>
          <Button asChild variant="outline">
            <Link href="/labels">Back to Labels</Link>
          </Button>
        </div>
      </div>
    )
  }

  if (!label) {
    return (
      <div className="flex min-h-[60vh] items-center justify-center">
        <div className="text-center">
          <h1 className="text-2xl font-bold mb-2">Label Not Found</h1>
          <p className="text-muted-foreground mb-4">
            The label you&apos;re looking for doesn&apos;t exist.
          </p>
          <Button asChild variant="outline">
            <Link href="/labels">Back to Labels</Link>
          </Button>
        </div>
      </div>
    )
  }

  const hasDescription = !!label.description && label.description.trim().length > 0
  // The same question SocialLinks asks, so the heading cannot outlive its
  // buttons: the API returns the social wrapper even for a label with none.
  const hasSocialLinks = hasRenderableSocialLink(label.social)
  const missingFacts = isAuthenticated ? missingLabelFacts(label) : []

  const openEditor = (focusField?: string) => {
    setEditFocusField(focusField)
    setIsEditing(true)
  }

  const showDescriptionPrompt = isAuthenticated && !hasDescription
  const description = hasDescription ? (
    <p className="text-sm leading-relaxed text-muted-foreground whitespace-pre-line">
      {label.description}
    </p>
  ) : showDescriptionPrompt ? (
    <p className="text-sm text-muted-foreground">
      Nobody has written about {label.name} yet. Know the story?{' '}
      <BracketLink label="Suggest description" onClick={() => openEditor('description')} />
    </p>
  ) : null

  // About and the label mates each have two places: the right column on desktop,
  // and between Catalog and Links on phones, where the right column would put
  // them below Links. The other copy is display:none, so one is ever read out.
  // The phone's About holds only the description: its profile lines are the
  // strip under the header.
  const desktopAbout = (description || presentFacts(facts).length > 0) && (
    <section className="hidden lg:block" data-testid="label-about">
      <SectionHeader title="About" as="h2" size="md" />
      <div className="space-y-3">
        {description}
        <LabelProfileFacts facts={facts} layout="column" />
      </div>
    </section>
  )
  const phoneAbout = description && (
    <section className="lg:hidden" data-testid="label-about-phone">
      <SectionHeader title="About" as="h2" size="md" />
      {description}
    </section>
  )
  const labelMates = (className: string) => (
    <LabelMates
      key={label.id}
      mates={profile?.label_mates ?? []}
      total={profile?.label_mate_total ?? 0}
      className={className}
    />
  )

  const sidebar = (
    <div className="space-y-7">
      {desktopAbout}
      {labelMates('hidden lg:block')}
      <EntityCollections entityType="label" entityId={label.id} />
    </div>
  )

  return (
    <>
    <EntityDetailLayout
      fallback={{ href: '/labels', label: 'Labels' }}
      entityName={label.name}
      header={
        <>
          <EntityHeader
            title={label.name}
            actionsPlacement="below"
            subtitle={
              <div className="space-y-1">
                <IdentityLine label={label} />
                {missingFacts.length > 0 && (
                  <p className="text-xs text-muted-foreground" data-testid="label-missing-facts">
                    {missingFactsSentence(missingFacts)}{' '}
                    <BracketLink
                      label={missingFacts.length === 1 ? 'Add it' : 'Add them'}
                      onClick={() => openEditor(missingFacts[0])}
                    />
                  </p>
                )}
              </div>
            }
            actions={
              <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
                <NotifyMeButton
                  entityType="label"
                  entityId={label.id}
                  entityName={label.name}
                  variant="bracket"
                  bracketLabel={LABEL_ALERT_LABEL}
                  bracketActiveLabel={LABEL_ALERT_ACTIVE_LABEL}
                  noun={LABEL_ALERT_NOUN}
                />
                <FollowButton
                  entityType="labels"
                  entityId={label.id}
                  entityName={label.name}
                  variant="bracket"
                />
                <AddToCollectionButton
                  entityType="label"
                  entityId={label.id}
                  entityName={label.name}
                  variant="bracket"
                />
                {isAuthenticated && (
                  <BracketLink
                    label={canEditDirectly ? 'Edit' : 'Suggest edit'}
                    onClick={() => openEditor()}
                  />
                )}
                {isAuthenticated && (
                  <BracketLink
                    label="Add tag"
                    onClick={() => setAddTagDialogOpen(true)}
                  />
                )}
                {isAuthenticated && (
                  <BracketLink
                    label="Report"
                    title="Report an issue"
                    onClick={() => setIsReportOpen(true)}
                  />
                )}
              </div>
            }
          />
          <EntitySaveSuccessBanner visible={saveBanner.isVisible} />
          <AttributionLine entityType="label" entityId={label.id} />
          <LabelProfileFacts facts={facts} layout="strip" className="mt-4 lg:hidden" />
        </>
      }
      sidebar={sidebar}
    >
      <div className="space-y-8">
        <div>
          <LabelUpcoming labelIdOrSlug={idOrSlug} labelId={label.id} labelName={label.name} />
          <LabelPlayer key={label.id} labelIdOrSlug={idOrSlug} />
        </div>
        <LabelRoster labelIdOrSlug={idOrSlug} />
        <LabelCatalog labelIdOrSlug={idOrSlug} labelId={label.id} />
        {labelMates('lg:hidden')}
        {phoneAbout}
        {hasSocialLinks && (
          <section>
            <SectionHeader title="Links" as="h2" size="md" />
            <SocialLinks social={label.social} />
          </section>
        )}
      </div>
    </EntityDetailLayout>

    {/* History + Discussion — shared container matches EntityDetailLayout's
        gutter + max-width so they align with the rest of the page (PSY-1026). */}
    <EntityDetailContainer>
      <RevisionHistory entityType="label" entityId={label.id} />
      {discussionsEnabled() && <CommentThread entityType="label" entityId={label.id} />}
    </EntityDetailContainer>

    {/* Edit Drawer (all authenticated users) */}
    {isAuthenticated && (
      <EntityEditDrawer
        open={isEditing}
        onOpenChange={(open) => {
          setIsEditing(open)
          if (!open) setEditFocusField(undefined)
        }}
        entityType="label"
        entityId={label.id}
        entityName={label.name}
        entity={label as unknown as Record<string, unknown>}
        canEditDirectly={!!canEditDirectly}
        focusField={editFocusField}
        onSuccess={(result) => {
          void refetchAfterMutation(queryClient, queryKeys.labels.detail(idOrSlug))
          saveBanner.handleSaveSuccess(result)
        }}
      />
    )}

    {isAuthenticated && (
      <AddTagDialog
        entityType="label"
        entityId={label.id}
        open={addTagDialogOpen}
        onOpenChange={setAddTagDialogOpen}
      />
    )}

    {/* Report Dialog (authenticated users) — PSY-666 */}
    {isAuthenticated && (
      <ReportEntityDialog
        open={isReportOpen}
        onOpenChange={setIsReportOpen}
        entityType="label"
        entityId={label.id}
        entityName={label.name}
      />
    )}
  </>
  )
}
