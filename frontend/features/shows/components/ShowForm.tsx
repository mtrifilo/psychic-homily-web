'use client'

import { useEffect, useMemo, useState } from 'react'
import { useRouter } from 'next/navigation'
import { useForm, type DeepKeys } from '@tanstack/react-form'
import { z } from 'zod'
import {
  AlertCircle,
  Loader2,
  Plus,
  Music,
  Calendar,
  MapPin,
  CheckCircle2,
  X,
  ShieldCheck,
  Info,
  EyeOff,
} from 'lucide-react'
import { useShowSubmit, type ShowSubmission } from '../hooks/useShowSubmit'
import {
  useRefreshAfterShowUpdate,
  useShowUpdate,
  type ShowUpdate,
  type ShowUpdateResponse,
} from '../hooks/useShowUpdate'
import { isShowTimezoneResolved } from '@/lib/utils/formatters'
import type { Venue } from '@/features/venues'
import { formatLocation, LOCATION_UNKNOWN } from '@/lib/formatLocation'
import { useDismissTimer } from '@/lib/hooks/common'
import type { ShowResponse, VenueResponse, OrphanedArtist } from '../types'
import type { ExtractedShowData } from '@/lib/types/extraction'
import { Button } from '@/components/ui/button'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Label } from '@/components/ui/label'
import { Checkbox } from '@/components/ui/checkbox'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
// Deep imports (not feature/forms barrels) on purpose: the root barrels are
// multi-route reachable, so barrel edges here would (a) create shows<->artists
// and shows<->venues value-import cycles and (b) hoist the artists/venues
// feature graphs into this form's client chunk (PSY-944/PSY-950).
// Type-only barrel imports (e.g. `import type { Venue }` above) are fine —
// they're erased at build and create no runtime edge.
import { FormField } from '@/components/forms/FormField'
import { ArtistInput } from '@/features/artists/components/ArtistInput'
import { VenueInput } from '@/features/venues/components/VenueInput'
import { OrphanedArtistsDialog } from './OrphanedArtistsDialog'
import { useAuthContext } from '@/lib/context/AuthContext'
import {
  type FormArtist,
  type FormValues,
  DEFAULT_SET_TYPE,
  SET_TYPE_OPTIONS,
  SET_TYPE_VALUES,
  toSetType,
  defaultFormValues,
  showToFormValues,
  resolveFormEventDate,
  parseCost,
  priceUpdateValue,
  removeArtistAtIndex,
  isVenueLocationEditable as computeVenueEditable,
  makeFormArtist,
  mergeExtraction,
  toArtistPayloads,
  billHasArtist,
  isBlankRow,
  isNameOnly,
  repeatedNameOnlyRows,
  nightCreateFields,
  nightUpdateFields,
  extractedVenueToSelected,
} from './show-form-utils'

/** The API's limit on what a source calls a night or an act. */
const KIND_MAX_LENGTH = 255

/** A checkbox with its label and the help line under it. */
function CheckboxField({
  id,
  checked,
  onChange,
  label,
  description,
}: {
  id: string
  checked: boolean
  onChange: (checked: boolean) => void
  label: string
  description: string
}) {
  return (
    <div className="flex items-start gap-2">
      <Checkbox
        id={id}
        checked={checked}
        onCheckedChange={value => onChange(value === true)}
        aria-describedby={`${id}-description`}
      />
      <div className="space-y-1">
        <Label htmlFor={id} className="leading-4">
          {label}
        </Label>
        <p id={`${id}-description`} className="text-xs text-muted-foreground">
          {description}
        </p>
      </div>
    </div>
  )
}

// Form validation schema
// How long the success flash shows before the parent is notified.
const SUCCESS_NOTIFY_DELAY_MS = 1500
// How long the success flash shows before redirecting to the submissions list.
const SUCCESS_REDIRECT_DELAY_MS = 2000

const venueFields = z.object({
  id: z.number().optional(),
  name: z.string().min(1, 'Venue name is required'),
  city: z.string().min(1, 'City is required'),
  // Required by the rule in makeShowFormSchema, never here, because whether a
  // blank state is acceptable depends on WHICH venue the payload names.
  // The API refuses a longer state (`shows.state` and `venues.state` are
  // VARCHAR(10)) with a body whose top-level message names no field.
  state: z.string().max(10, 'State must be 10 characters or fewer'),
  address: z.string(),
})

const showFormFields = {
  title: z.string(),
  artists: z
    .array(
      z.object({
        // Transient UI-only identifier for stable React keys.
        _clientId: z.string(),
        // Whether a blank name is allowed depends on the other rows and the
        // title, so makeShowFormSchema decides it.
        name: z.string(),
        set_type: z.enum(SET_TYPE_VALUES),
        matched_id: z.number().optional(),
        matched_by_name: z.boolean().optional(),
        instagram_handle: z.string().optional(),
        name_only: z.boolean().optional(),
        kind: z.string().optional(),
        stored_place: z
          .object({ row: z.number(), stated: z.number().nullable() })
          .optional(),
      })
    ),
  night_kind: z.string(),
  is_party_night: z.boolean(),
  stored_night: z
    .object({
      has_artists: z.boolean(),
      text_acts: z.array(
        z.object({
          name: z.string(),
          kind: z.string().optional(),
          position: z.number().optional(),
        })
      ),
      night_kind: z.string(),
      is_party_night: z.boolean(),
    })
    .optional(),
  date: z.string().min(1, 'Date is required').refine(
    (val) => {
      if (!val) return true
      const today = new Date()
      today.setHours(0, 0, 0, 0)
      const selected = new Date(val + 'T00:00:00')
      return selected >= today
    },
    { message: 'Date cannot be in the past' }
  ),
  time: z.string(),
  cost: z.string(),
  door_cost: z.string(),
  ages: z.string(),
  description: z.string(),
  image_url: z
    .string()
    .max(2048, 'Image URL must be 2048 characters or fewer'),
}

/**
 * The form's rules, with the ONE venue that may be saved without naming a
 * state supplied by the caller.
 *
 * A blank state field is an exemption, not a mode. The submit composes
 * event_date through `resolveFormEventDate(value, selectedVenue.timezone)`,
 * which prefers the venue's resolved IANA zone and consults the state only when
 * there is none; a blank state then resolves FALLBACK_SHOW_TIMEZONE. So a blank
 * state is safe exactly when the zone that expression returns is a zone the
 * form MEANT, which `stateLessVenueId` names the venue of: on an edit, the
 * venue the date and time fields were already read against; on a create with a
 * locked prefilled venue, a venue carrying a resolved zone of its own, which
 * dominates the blank state.
 *
 * Both halves of the predicate are load-bearing. `stateLessVenueId !== undefined`
 * keeps a venue-less show, whose id is also undefined, from matching on
 * `undefined === undefined`. `venue.id === stateLessVenueId` keeps a DIFFERENT
 * state-less venue picked mid-edit from inheriting the exemption, which would
 * re-anchor the show whenever the two venues resolve different zones.
 *
 * Everything else keeps the plain requirement: a state the user cleared, a
 * different venue picked mid-edit, a venue typed in by name (where nothing but
 * the state identifies a zone), and every other create.
 *
 * This is deliberately STRICTER than the backend. `associateVenues` resolves a
 * venue carrying an id by primary key and would accept any of those, since only
 * its id-less fallback, `VenueService.FindOrCreateVenue` in
 * backend/internal/services/catalog/venue.go, reads the state at all: it
 * REQUIRES one, matches on (name, city), and spends the state on the new
 * venue's slug. The backend has no stake in the zone; this rule does, because
 * the field it guards is what the submit composes event_date from.
 *
 * The rule sits on the venue object rather than the state field so it can read
 * the id; `path` puts the message back on the state field, which is where the
 * user can act on it.
 *
 * KNOWN GAPS, none of them closed by this rule, all of them equally open
 * before it:
 * - A state the US map does not list resolves to the same fallback, so a venue
 *   with `state: 'England'` and no `timezone` still composes in it. Naming a
 *   state is not naming a zone.
 * - EDITING the state re-anchors the instant, because the submit reads this
 *   field. Filling in a blank state is the reachable form of that.
 * - Whitespace passes, since the rule tests emptiness rather than content.
 *
 * `venueTimezone` is the selected venue's own IANA zone, which the whole-object
 * rule below needs and no field carries.
 */
function makeShowFormSchema(
  stateLessVenueId: number | undefined,
  venueTimezone: string | null | undefined
) {
  return z
    .object({
      ...showFormFields,
      venue: venueFields.refine(
        venue =>
          venue.state !== '' ||
          (stateLessVenueId !== undefined && venue.id === stateLessVenueId),
        { message: 'State is required', path: ['state'] }
      ),
    })
    // The bill can be left blank for a night that names nobody. A blank row
    // beside a named one is an unfinished entry. A name-only act does not name
    // the show, so without an artist the title has to.
    .superRefine(({ artists, title }, ctx) => {
      if (!artists.every(isBlankRow)) {
        artists.forEach((row, index) => {
          if (!isBlankRow(row)) return
          ctx.addIssue({
            code: 'custom',
            path: ['artists', index, 'name'],
            message: 'Artist name is required',
          })
        })
      }
      for (const index of repeatedNameOnlyRows(artists)) {
        ctx.addIssue({
          code: 'custom',
          path: ['artists', index, 'name'],
          message: 'This name is on the bill twice.',
        })
      }
      if (!billHasArtist(artists) && title.trim() === '') {
        ctx.addIssue({
          code: 'custom',
          path: ['title'],
          message: 'Add an artist or a show title.',
        })
      }
    })
    // A wall clock inside the hour a spring-forward skips is not a time that
    // happened, and every instant available to stand for it is a clock the
    // submitter did not type: on America/Chicago's 2026-03-08, 2:30 AM resolves
    // to the same instant 1:30 AM does. Nothing downstream can tell that
    // instant from a correct one, so the save is refused here instead.
    //
    // On the whole object because the rule needs three fields plus the venue's
    // zone. `path` puts the message on the time field, which is the one the
    // user can act on: a blank time field is read as DEFAULT_EVENT_TIME, so the
    // clock this judges is always the clock the submit would send. An ambiguous
    // clock, the one a fall-back makes happen twice, is NOT refused: it
    // happened, and either instant is defensible.
    //
    // Zod runs a whole-object rule even when a field rule has already failed,
    // so this reaches a date field the user has not filled in. There is no
    // clock to judge then, and `showFormFields.date` already reports it.
    .superRefine((value, ctx) => {
      const resolved = resolveFormEventDate(value, venueTimezone)
      if (!resolved || resolved.clockExists) return
      ctx.addIssue({
        code: 'custom',
        path: ['time'],
        message:
          "This time does not exist on this date: the clocks in this venue's timezone move forward through it. Pick a different time.",
      })
    })
}

/** The form's name for the field a schema issue is on, as in `artists[0].name`. */
function fieldNameOf(path: readonly PropertyKey[]): string {
  return path.reduce<string>((name, key) => {
    if (typeof key === 'number') return `${name}[${key}]`
    return name ? `${name}.${String(key)}` : String(key)
  }, '')
}

/** Pre-filled venue data for locking venue selection */
interface PrefilledVenue {
  id: number
  slug: string
  name: string
  city: string
  state: string
  address?: string | null
  /**
   * The venue's IANA zone, used to anchor the submitted event_date (PSY-1873).
   * Optional so existing callers compile; omitting it puts the show back on the
   * US state map, which is wrong for any venue outside the US.
   */
  timezone?: string | null
  verified?: boolean
}

interface ShowFormProps {
  /** Mode for the form - 'create' for new shows, 'edit' for updating existing */
  mode: 'create' | 'edit'
  /** Initial show data for pre-filling the form (required for edit mode) */
  initialData?: ShowResponse
  /** Pre-filled venue (locks venue selection) */
  prefilledVenue?: PrefilledVenue
  /** Callback after successful submission */
  onSuccess?: () => void
  /** Callback when cancel button is clicked (only shown in edit mode) */
  onCancel?: () => void
  /** Whether to redirect to shows page after create (defaults to true for create mode) */
  redirectOnCreate?: boolean
  /** AI-extracted show data to populate form (used with AIFormFiller) */
  initialExtraction?: ExtractedShowData
}

export function ShowForm({
  mode,
  initialData,
  prefilledVenue,
  onSuccess,
  onCancel,
  redirectOnCreate = true,
  initialExtraction,
}: ShowFormProps) {
  const router = useRouter()
  const { user } = useAuthContext()
  const submitMutation = useShowSubmit()
  const updateMutation = useShowUpdate()
  const [showSuccess, setShowSuccess] = useState(false)
  const [isPrivateShow, setIsPrivateShow] = useState(false)
  const [orphanedArtists, setOrphanedArtists] = useState<OrphanedArtist[]>([])
  const [showOrphanDialog, setShowOrphanDialog] = useState(false)
  const refreshAfterUpdate = useRefreshAfterShowUpdate()
  // The update left this refetch to the form. As a cleanup it also runs when
  // the form goes away with the question unanswered.
  useEffect(
    () => (showOrphanDialog ? refreshAfterUpdate : undefined),
    [showOrphanDialog, refreshAfterUpdate]
  )

  // Track selected venue for editability checks.
  // Initialize from prefilledVenue, initialData (edit mode), a matched AI
  // extraction (create mode), or null. The form is remounted via `key` when a
  // new extraction arrives, so this initializer runs once per extraction —
  // mirroring what the old prop-derived effect did imperatively (PSY-795).
  const [selectedVenue, setSelectedVenue] = useState<VenueResponse | null>(
    () => {
      if (prefilledVenue) {
        return {
          id: prefilledVenue.id,
          slug: prefilledVenue.slug,
          name: prefilledVenue.name,
          city: prefilledVenue.city,
          state: prefilledVenue.state,
          address: prefilledVenue.address ?? null,
          timezone: prefilledVenue.timezone ?? null,
          verified: prefilledVenue.verified ?? false,
        }
      }
      if (initialData) {
        return initialData.venues[0] ?? null
      }
      return extractedVenueToSelected(initialExtraction)
    }
  )

  // The locked venue's location line. formatLocation, not a template, so a
  // venue with no state on file does not render a trailing comma. Its
  // stand-alone placeholder is dropped rather than printed beside a venue name
  // that already stated the place. PrefilledVenue carries no `country`, so this
  // line names city and state only, where the venue's own page names all three.
  const prefilledLocationText = prefilledVenue
    ? formatLocation(prefilledVenue)
    : ''
  const prefilledLocation =
    prefilledLocationText === LOCATION_UNKNOWN ? '' : prefilledLocationText

  const isEditMode = mode === 'edit'
  const isAdmin = user?.is_admin ?? false
  const mutation = isEditMode ? updateMutation : submitMutation

  const isVenueLocationEditable = computeVenueEditable(isAdmin, selectedVenue, !!prefilledVenue)

  // Compute initial values based on mode. In create mode, AI-extracted data
  // (PSY-795) is folded into the defaults here so TanStack Form reads it as
  // `defaultValues` at mount — the parent remounts the form via `key` on each
  // new extraction. Edit / prefilled-venue paths take precedence; the
  // AIFormFiller only renders on the create page so they never co-occur with
  // an extraction in practice.
  const initialFormValues = (() => {
    if (isEditMode && initialData) {
      return showToFormValues(initialData)
    }
    if (prefilledVenue) {
      return {
        ...defaultFormValues,
        venue: {
          id: prefilledVenue.id,
          name: prefilledVenue.name,
          city: prefilledVenue.city,
          state: prefilledVenue.state,
          address: prefilledVenue.address || '',
        },
      }
    }
    return mergeExtraction(defaultFormValues, initialExtraction)
  })()

  // The one venue this save may name without a state, or undefined when there
  // is none. Both branches name a venue whose blank state costs the submit
  // nothing: an edit's opened-on venue is the one the date and time fields on
  // screen were already read in, and a prefilled venue with a resolved zone
  // composes in that zone, which `resolveShowTimezone` prefers over the state.
  // A prefilled venue with no resolved zone keeps the requirement, since there
  // a blank state would silently anchor the show to FALLBACK_SHOW_TIMEZONE.
  //
  // Captured once, in a state initializer, for the same reason TanStack Form
  // reads `defaultValues` once: it has to describe the values the form is
  // holding. Recomputing it per render would let a background refetch that
  // fills the venue's state in revoke the exemption mid-edit, and the field is
  // disabled for a non-admin on a verified venue, so that error would land on
  // a control the user cannot act on.
  //
  // The edit branch is gated on `initialData` rather than on `isEditMode` alone
  // so it decides on the same condition the submit branch below does;
  // `mode="edit"` without initialData builds a CREATE payload, whose venue is
  // the prefilled one when there is one.
  const [stateLessVenueId] = useState(() => {
    if (isEditMode && initialData) {
      return initialFormValues.venue.state === ''
        ? initialFormValues.venue.id
        : undefined
    }
    if (
      prefilledVenue &&
      prefilledVenue.state === '' &&
      isShowTimezoneResolved(prefilledVenue.state, prefilledVenue.timezone)
    ) {
      return prefilledVenue.id
    }
    return undefined
  })

  const formSchema = useMemo(
    () => makeShowFormSchema(stateLessVenueId, selectedVenue?.timezone),
    [stateLessVenueId, selectedVenue?.timezone]
  )

  // Track venue name for showing/hiding the "new venue" warning. Seed it from
  // the extraction so the new/verified-venue banners render correctly on the
  // first paint after a remount (mirrors the prior effect's setVenueName).
  const [venueName, setVenueName] = useState(() => initialFormValues.venue.name)

  // Timers must not outlive unmount, see useDismissTimer (PSY-1664). A stray
  // `router.push` would also navigate a user who already left.
  //
  // The two success paths below (update, and create-without-redirect) are
  // mutually exclusive, so they share one timer.
  const { schedule: scheduleSuccessNotify } = useDismissTimer(() => {
    onSuccess?.()
  }, SUCCESS_NOTIFY_DELAY_MS)
  const { schedule: scheduleSubmissionsRedirect } = useDismissTimer(() => {
    router.push('/contribute/submissions')
  }, SUCCESS_REDIRECT_DELAY_MS)

  const form = useForm({
    defaultValues: initialFormValues,
    onSubmit: async ({ value }) => {
      // Combine date and time into a UTC instant, read in the zone the show
      // will be RENDERED in. resolveFormEventDate prefers the selected venue's
      // own IANA zone and only falls back to the US state map, which answers
      // America/Phoenix for every non-US venue (PSY-1873): keying on the state
      // alone wrote a Leeds 8pm show as 03:00Z and the show page then rendered
      // it at 4:00 AM the next day. The same zone resolver reads the instant back
      // in showToFormValues, so an edit round-trips instead of shifting the row.
      //
      // With ONE exception, pinned by "the form round trip across a DST
      // transition" in lib/utils/timeUtils.test.ts: a fall-back overlap has two
      // instants for one wall clock, and reading either one back gives that
      // clock, so re-saving a row stored on the occurrence this resolver does
      // not pick moves it by the transition's step.
      //
      // makeShowFormSchema calls this same function on the same values: its
      // venue rule decides when `value.venue.state` may be blank by reasoning
      // about the zone this returns, and its whole-object rule refuses a wall
      // clock the zone does not have. This body is only reached once both have
      // passed, so `clockExists` is true here and is not re-read, and
      // `showFormFields.date` has already rejected every date that resolves to
      // no clock at all.
      const resolved = resolveFormEventDate(value, selectedVenue?.timezone)
      if (!resolved) return
      const eventDate = resolved.eventDate

      const price = parseCost(value.cost)
      // Independent of `price`: a blank door field leaves door_price absent on
      // a create, and never falls back to the advance price (PSY-1864).
      const doorPrice = parseCost(value.door_cost)

      if (isEditMode && initialData) {
        // Build update payload including venues and artists
        const updates: ShowUpdate = {
          title: value.title || undefined,
          event_date: eventDate,
          city: value.venue.city,
          // A BLANK state field omits the key, which the API reads as "leave
          // this column alone", rather than writing an empty string.
          //
          // The form's venue rule only lets the field be blank for the show's
          // OWN state-less venue, so a blank here is always a gap in that
          // VENUE's record rather than a claim about the show. Writing it
          // through would destroy a value the editor never saw or touched:
          // `shows.state` is read by state-filtered listings, the shows-cities
          // aggregation (which drops rows where it is empty), tag city/state
          // pairs, alert filter matching, and ShowCard's own zone fallback.
          //
          // This is not a tri-state like the price fields: there is no gesture
          // that clears `shows.state` from here, and there was none before the
          // field could be blank at all.
          state: value.venue.state || undefined,
          price: priceUpdateValue(value.cost, price, initialData.price),
          door_price: priceUpdateValue(
            value.door_cost,
            doorPrice,
            initialData.door_price
          ),
          age_requirement: value.ages || undefined,
          description: value.description || undefined,
          image_url: value.image_url || undefined,
          venues: [
            {
              id: value.venue.id,
              name: value.venue.name,
              city: value.venue.city,
              state: value.venue.state,
              address: value.venue.address || undefined,
            },
          ],
          artists: toArtistPayloads(value.artists),
          ...nightUpdateFields(value),
        }

        updateMutation.mutate(
          { showId: initialData.id, updates },
          {
            onSuccess: (data: ShowUpdateResponse) => {
              setShowSuccess(true)
              if (
                data.orphaned_artists &&
                data.orphaned_artists.length > 0
              ) {
                setOrphanedArtists(data.orphaned_artists)
                setShowOrphanDialog(true)
              } else {
                scheduleSuccessNotify()
              }
            },
          }
        )
      } else {
        // Build create submission payload
        const submission: ShowSubmission = {
          title: value.title || undefined,
          event_date: eventDate,
          city: value.venue.city,
          // Sent as-is, including the blank the venue rule above allows for a
          // prefilled venue with its own zone. A create has no stored column to
          // preserve, so there is no key to omit the way the edit branch does,
          // and `shows.state` is the honest empty for a venue outside the US
          // state map. It costs the row its place in the shows-cities
          // aggregation, which drops an empty state, so the city never becomes
          // a filter option.
          state: value.venue.state,
          price,
          door_price: doorPrice,
          age_requirement: value.ages || undefined,
          description: value.description || undefined,
          venues: [
            {
              id: value.venue.id,
              name: value.venue.name,
              city: value.venue.city,
              state: value.venue.state,
              address: value.venue.address || undefined,
            },
          ],
          artists: toArtistPayloads(value.artists),
          ...nightCreateFields(value),
          // Only include is_private for new/unverified venue submissions
          is_private: isPrivateShow || undefined,
        }

        submitMutation.mutate(submission, {
          onSuccess: data => {
            const isPrivate = data.status === 'private'
            form.reset()
            setIsPrivateShow(false)

            if (isPrivate) {
              // Private shows redirect with dialog trigger
              router.push('/contribute/submissions?submitted=private')
            } else if (redirectOnCreate) {
              // Approved submissions show brief success then redirect
              setShowSuccess(true)
              scheduleSubmissionsRedirect()
            } else {
              setShowSuccess(true)
              scheduleSuccessNotify()
            }
          },
        })
      }
    },
    validators: {
      onSubmit: formSchema,
    },
    listeners: {
      // A field's own edit clears its submit error. A rule that reads several
      // fields can also be answered on another one, and its error would then
      // stay and keep the button disabled.
      onChange: ({ formApi }) => {
        const { fieldMeta, values } = formApi.state
        const failed = (Object.keys(fieldMeta) as DeepKeys<FormValues>[]).filter(
          name => fieldMeta[name]?.errorMap.onSubmit
        )
        if (failed.length === 0) return
        const issues = formSchema.safeParse(values).error?.issues ?? []
        const standing = new Set(issues.map(issue => fieldNameOf(issue.path)))
        for (const name of failed) {
          if (standing.has(name)) continue
          formApi.setFieldMeta(name, meta => ({
            ...meta,
            errorMap: { ...meta.errorMap, onSubmit: undefined },
          }))
        }
      },
    },
  })

  // Handle venue selection to auto-fill city/state and track selected venue
  const handleVenueSelect = (venue: Venue | null) => {
    if (venue) {
      // Store the full venue object for editability checks. `timezone` is
      // carried for the event_date anchoring in onSubmit (PSY-1873), not for
      // editability. Dropping it here is what sent a non-US venue's show
      // through the US state map.
      setSelectedVenue({
        id: venue.id,
        slug: venue.slug,
        name: venue.name,
        address: venue.address,
        city: venue.city,
        state: venue.state,
        timezone: venue.timezone,
        verified: venue.verified,
      })
      // Set each child field individually so that each field subscriber
      // is notified directly (parent setFieldValue may not propagate to children)
      form.setFieldValue('venue.id', venue.id)
      form.setFieldValue('venue.name', venue.name)
      form.setFieldValue('venue.city', venue.city)
      form.setFieldValue('venue.state', venue.state)
      form.setFieldValue('venue.address', venue.address || '')
      // Reset private show option when selecting a verified venue
      if (venue.verified) {
        setIsPrivateShow(false)
      }
    } else {
      // Cleared venue selection (user is typing a new venue)
      setSelectedVenue(null)
      form.setFieldValue('venue.id', undefined)
    }
  }

  const handleAddArtist = () => {
    const currentArtists = form.getFieldValue('artists')
    form.setFieldValue('artists', [
      ...currentArtists,
      makeFormArtist({
        name: '',
        set_type: DEFAULT_SET_TYPE,
        matched_id: undefined,
        instagram_handle: undefined,
      }),
    ])
  }

  const handleRemoveArtist = (index: number) => {
    const currentArtists = form.getFieldValue('artists')
    const result = removeArtistAtIndex(currentArtists, index)
    if (result) {
      form.setFieldValue('artists', result)
    }
  }

  // Render success state (only shown for approved/edit submissions, pending/private redirect immediately)
  if (showSuccess) {
    return (
      <div className="flex flex-col items-center justify-center py-8 text-center">
        <div className="rounded-full bg-primary/10 p-3 mb-3">
          <CheckCircle2 className="h-6 w-6 text-primary" />
        </div>
        <h2 className="text-lg font-semibold mb-1">
          {isEditMode ? 'Show Updated!' : 'Show Submitted!'}
        </h2>
        <p className="text-sm text-muted-foreground mb-3">
          {isEditMode
            ? 'Your changes have been saved.'
            : 'Your show has been added.'}
        </p>
        <Loader2 className="h-4 w-4 animate-spin text-muted-foreground" />
        {/* While this is open nothing else finishes the form. */}
        <OrphanedArtistsDialog
          open={showOrphanDialog}
          artists={orphanedArtists}
          onClose={() => {
            setShowOrphanDialog(false)
            onSuccess?.()
          }}
        />
      </div>
    )
  }

  return (
    <form
      onSubmit={e => {
        e.preventDefault()
        e.stopPropagation()
        form.handleSubmit()
      }}
      className="space-y-6"
    >
      {/* Form Header */}
      <div className="space-y-1.5 pb-2">
        <h3 className="text-lg font-semibold">Show Details</h3>
        <p className="text-sm text-muted-foreground">
          Fill out the information below to add a show. Artists and venues will
          be matched or created automatically.
        </p>
      </div>

      {/* Artists Section */}
      <div className="space-y-4">
        <div className="flex items-center gap-2">
          <Music className="h-4 w-4 text-muted-foreground" />
          <h3 className="font-medium">Artists</h3>
        </div>
        <p className="text-xs text-muted-foreground">
          No named acts, like a dance party? Leave this blank and put the
          night&apos;s name in the show title.
        </p>

        <form.Field name="artists" mode="array">
          {artistsField => (
            <div className="space-y-4">
              {artistsField.state.value.map(({ _clientId }: FormArtist, index: number) => (
                // The array field re-renders for a change of length only, so each
                // row reads its own values here.
                <form.Subscribe
                  key={_clientId}
                  selector={state => state.values.artists[index]}
                >
                  {artist => {
                    if (!artist) return null
                    const isNew = !artist.matched_id && !isBlankRow(artist)
                    const nameOnly = isNew && isNameOnly(artist)
                    // A typed name can equal an artist's by chance, so only a
                    // picked artist settles that the act has a page.
                    const canBeNameOnly = isNew || Boolean(artist.matched_by_name)
                    return (
                      <div className="space-y-2">
                        <form.Field name={`artists[${index}].name`}>
                          {field => (
                            <ArtistInput
                              field={field}
                              index={index}
                              showRemoveButton={artistsField.state.value.length > 1}
                              onRemove={() => handleRemoveArtist(index)}
                              keepTypedName={nameOnly}
                              onArtistMatch={(artistId, picked) => {
                                form.setFieldValue(`artists[${index}].matched_id`, artistId)
                                form.setFieldValue(
                                  `artists[${index}].matched_by_name`,
                                  artistId !== undefined && !picked
                                )
                                if (artistId) {
                                  // Clear instagram for matched artists
                                  form.setFieldValue(`artists[${index}].instagram_handle`, undefined)
                                  // A matched artist has a page, so it is never name only
                                  form.setFieldValue(`artists[${index}].name_only`, false)
                                  form.setFieldValue(`artists[${index}].kind`, '')
                                }
                              }}
                            />
                          )}
                        </form.Field>
                        {canBeNameOnly && (
                          <form.Field name={`artists[${index}].name_only`}>
                            {field => (
                              <CheckboxField
                                id={field.name}
                                checked={field.state.value ?? false}
                                onChange={checked => {
                                  if (checked) {
                                    form.setFieldValue(`artists[${index}].matched_id`, undefined)
                                    form.setFieldValue(`artists[${index}].matched_by_name`, false)
                                  }
                                  field.handleChange(checked)
                                }}
                                label="Name only, no artist page"
                                description="For a DJ, host, comedian or similar. An artist page is for a musical artist who releases music and plays live. The name shows as plain text, with no link."
                              />
                            )}
                          </form.Field>
                        )}
                        {nameOnly && (
                          <form.Field name={`artists[${index}].kind`}>
                            {field => (
                              <FormField
                                field={field}
                                label="Kind (optional)"
                                placeholder="DJ set, comedy, host"
                                description="The source's own word. Leave blank if it gives none."
                                maxLength={KIND_MAX_LENGTH}
                              />
                            )}
                          </form.Field>
                        )}
                        {/* Bill role. Shown for every artist, in every editor: the
                            slot an act played is a curated fact somebody has to
                            state, and it is never inferred from row order. Leaving
                            it on the default says "slot unknown", which is the
                            honest answer when nobody knows. A name-only act has no
                            role to store, so it has no selector; its row keeps the
                            value for when the box is unticked. */}
                        {!nameOnly && (
                          <form.Field name={`artists[${index}].set_type`}>
                            {field => (
                              <div className="space-y-2">
                                <Label htmlFor={field.name}>
                                  Bill role {index + 1}
                                </Label>
                                <Select
                                  value={field.state.value}
                                  onValueChange={value =>
                                    field.handleChange(toSetType(value))
                                  }
                                >
                                  {/* Named by the visible <Label> alone. An extra
                                      aria-label would override it with text the user
                                      cannot see, breaking WCAG 2.5.3 (Label in Name)
                                      for anyone driving this by voice. */}
                                  <SelectTrigger id={field.name} className="w-full">
                                    <SelectValue />
                                  </SelectTrigger>
                                  <SelectContent>
                                    {SET_TYPE_OPTIONS.map(option => (
                                      <SelectItem key={option.value} value={option.value}>
                                        {option.label}
                                      </SelectItem>
                                    ))}
                                  </SelectContent>
                                </Select>
                              </div>
                            )}
                          </form.Field>
                        )}
                        {/* Instagram handle input - only for new (unmatched) artists with a name */}
                        {isNew && !nameOnly && (
                          <form.Field name={`artists[${index}].instagram_handle`}>
                            {field => (
                              <FormField
                                field={field}
                                label="Instagram Handle (Optional)"
                                placeholder="@artistname"
                              />
                            )}
                          </form.Field>
                        )}
                      </div>
                    )
                  }}
                </form.Subscribe>
              ))}
              <Button
                type="button"
                variant="outline"
                size="sm"
                onClick={handleAddArtist}
              >
                <Plus className="h-4 w-4 mr-2" />
                Add another artist
              </Button>
            </div>
          )}
        </form.Field>
      </div>

      {/* Show Title (Optional) */}
      <form.Field name="title">
        {field => (
          <FormField
            field={field}
            label="Show Title (Optional)"
            placeholder="Leave blank to auto-generate from artists"
            description="The night's own name. Needed when no artist is listed."
          />
        )}
      </form.Field>

      <form.Field name="night_kind">
        {field => (
          <FormField
            field={field}
            label="Kind of night (optional)"
            placeholder="dance party, karaoke"
            description="The source's own words. Leave blank if it gives none."
            maxLength={KIND_MAX_LENGTH}
          />
        )}
      </form.Field>

      {/* A show with an artist is a concert, so the box is there only without
          one. */}
      <form.Subscribe selector={state => billHasArtist(state.values.artists)}>
        {hasArtist =>
          !hasArtist && (
            <form.Field name="is_party_night">
              {field => (
                <CheckboxField
                  id={field.name}
                  checked={field.state.value}
                  onChange={field.handleChange}
                  label="This is a party or dance night"
                  description="A party night shows only in the shows list and on the venue's page. Leave this unticked for a concert with no lineup yet."
                />
              )}
            </form.Field>
          )
        }
      </form.Subscribe>

      {/* Venue Section */}
      <div className="space-y-4">
        <div className="flex items-center gap-2">
          <MapPin className="h-4 w-4 text-muted-foreground" />
          <h3 className="font-medium">Venue & Location</h3>
        </div>

        {prefilledVenue ? (
          <div className="space-y-2">
            <Label>Venue</Label>
            <div className="flex items-center gap-2 px-3 py-2 rounded-md bg-muted border">
              <MapPin className="h-4 w-4 text-muted-foreground" />
              <span className="font-medium">{prefilledVenue.name}</span>
              {prefilledLocation && (
                <span className="text-muted-foreground">
                  — {prefilledLocation}
                </span>
              )}
            </div>
          </div>
        ) : (
          <form.Field name="venue.name">
            {field => (
              <VenueInput
                field={field}
                onVenueSelect={handleVenueSelect}
                onVenueNameChange={setVenueName}
                selectedVenueId={selectedVenue?.id}
              />
            )}
          </form.Field>
        )}

        <div className="grid grid-cols-2 gap-4">
          <form.Field name="venue.city">
            {field => (
              <FormField
                field={field}
                label="City"
                placeholder="Phoenix"
                disabled={!isVenueLocationEditable}
              />
            )}
          </form.Field>

          <form.Field name="venue.state">
            {field => (
              <FormField
                field={field}
                label="State"
                placeholder="AZ"
                disabled={!isVenueLocationEditable}
              />
            )}
          </form.Field>
        </div>

        <form.Field name="venue.address">
          {field => (
            <FormField
              field={field}
              label="Address (Optional)"
              placeholder="123 Main St"
              disabled={!isVenueLocationEditable}
            />
          )}
        </form.Field>

        {/* Verified venue indicator (for non-admins with verified venue selected, but not for prefilled venues) */}
        {selectedVenue?.verified && !isAdmin && !prefilledVenue && (
          <div className="flex items-start gap-2 rounded-md bg-emerald-500/10 border border-emerald-500/20 p-3">
            <ShieldCheck className="h-4 w-4 text-emerald-500 mt-0.5 flex-shrink-0" />
            <div className="text-sm">
              <p className="font-medium text-emerald-600 dark:text-emerald-400">
                Verified Venue
              </p>
              <p className="text-muted-foreground text-xs mt-0.5">
                This venue has been verified by our team. Location details are
                locked to ensure accuracy. Contact an admin if changes are
                needed.
              </p>
            </div>
          </div>
        )}

        {/* New venue info (for non-admins entering a new venue) */}
        {!selectedVenue && !isAdmin && venueName && (
          <div className="space-y-3">
            <div className="flex items-start gap-2 rounded-md bg-blue-500/10 border border-blue-500/20 p-3">
              <Info className="h-4 w-4 text-blue-500 mt-0.5 flex-shrink-0" />
              <div className="text-sm">
                <p className="font-medium text-blue-600 dark:text-blue-400">
                  New Venue
                </p>
                <p className="text-muted-foreground text-xs mt-0.5">
                  Your show will be published with city-only location until the
                  venue is verified. This protects venue privacy for
                  new or unconfirmed locations.
                </p>
              </div>
            </div>

            {/* Private show option - only shown for new venues in create mode */}
            {!isEditMode && (
              <div className="flex items-start gap-3 rounded-md bg-slate-500/10 border border-slate-500/20 p-3">
                <Checkbox
                  id="is-private-show"
                  checked={isPrivateShow}
                  onCheckedChange={checked => setIsPrivateShow(!!checked)}
                  className="mt-0.5"
                />
                <label
                  htmlFor="is-private-show"
                  className="text-sm"
                >
                  <span className="font-medium flex items-center gap-1.5">
                    <EyeOff className="h-3.5 w-3.5" />
                    Do not publish - this show is just for my list
                  </span>
                  <p className="text-muted-foreground text-xs mt-0.5">
                    Private shows will only appear in your personal list.
                  </p>
                </label>
              </div>
            )}
          </div>
        )}
      </div>

      {/* Date & Time Section */}
      <div className="space-y-4">
        <div className="flex items-center gap-2">
          <Calendar className="h-4 w-4 text-muted-foreground" />
          <h3 className="font-medium">Date & Time</h3>
        </div>

        <div className="grid grid-cols-2 gap-4">
          <form.Field name="date">
            {field => <FormField field={field} label="Date" type="date" />}
          </form.Field>

          <form.Field name="time">
            {field => <FormField field={field} label="Time" type="time" />}
          </form.Field>
        </div>
      </div>

      {/* Additional Details */}
      <div className="space-y-4">
        <h3 className="font-medium">Additional Details</h3>

        {/* Cost and Door Cost sit side by side so the pair reads as one fact
            with two halves. Cost alone is the common case and stays the whole
            statement; Door Cost is filled only when the listing states a
            separate door price (PSY-1864).
            Three children in a 2-col grid, so Ages now falls to its own row
            with an empty cell beside it. That is deliberate: keeping the price
            pair adjacent outranks the ragged cell. If you tidy this row, move
            Ages -- do not split Cost from Door Cost. */}
        <div className="grid grid-cols-2 gap-4">
          <form.Field name="cost">
            {field => (
              <FormField
                field={field}
                label="Cost (Optional)"
                placeholder="$20, Free"
              />
            )}
          </form.Field>

          <form.Field name="door_cost">
            {field => (
              <FormField
                field={field}
                label="Door Cost (Optional)"
                placeholder="$25, only if it differs"
              />
            )}
          </form.Field>

          <form.Field name="ages">
            {field => (
              <FormField
                field={field}
                label="Ages (Optional)"
                placeholder="21+, All Ages"
              />
            )}
          </form.Field>
        </div>

        <form.Field name="description">
          {field => (
            <FormField
              field={field}
              label="Description (Optional)"
              type="textarea"
              placeholder="Additional show details..."
            />
          )}
        </form.Field>

        {/* PSY-521: image URL is editable on existing shows. New submissions
            don't expose it — most shows arrive without imagery and curators
            add a flyer URL after the fact. */}
        {isEditMode && (
          <form.Field name="image_url">
            {field => (
              <FormField
                field={field}
                label="Image URL (Optional)"
                type="url"
                placeholder="https://..."
              />
            )}
          </form.Field>
        )}
      </div>

      {mutation.error && (
        <Alert variant="destructive">
          <AlertCircle className="h-4 w-4" />
          <AlertDescription>{mutation.error.message}</AlertDescription>
        </Alert>
      )}

      {/* Action Buttons */}
      <div className={isEditMode ? 'flex gap-3' : ''}>
        {isEditMode && onCancel && (
          <Button
            type="button"
            variant="outline"
            className="flex-1"
            onClick={onCancel}
          >
            <X className="h-4 w-4 mr-2" />
            Cancel
          </Button>
        )}
        <form.Subscribe
          selector={state => [state.canSubmit, state.isSubmitting]}
        >
          {([canSubmit, isSubmitting]) => (
            <Button
              type="submit"
              className={isEditMode ? 'flex-1' : 'w-full'}
              disabled={!canSubmit || isSubmitting || mutation.isPending}
            >
              {isSubmitting || mutation.isPending ? (
                <>
                  <Loader2 className="h-4 w-4 animate-spin mr-2" />
                  {isEditMode ? 'Saving...' : 'Submitting...'}
                </>
              ) : isEditMode ? (
                'Save Changes'
              ) : (
                'Submit Show'
              )}
            </Button>
          )}
        </form.Subscribe>
      </div>
    </form>
  )
}
