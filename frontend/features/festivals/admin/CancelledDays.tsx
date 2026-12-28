'use client'

import { useState } from 'react'
import { Loader2, Trash2 } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { DateInput } from '@/components/ui/date-input'
import { Label } from '@/components/ui/label'
import { AdminFormField } from '@/components/admin/AdminFormLayout'
import { InlineErrorBanner } from '@/components/shared'
import { outboundRel } from '@/lib/outboundRel'
import {
  useCancelFestivalDay,
  useRestoreFestivalDay,
} from '../hooks/useAdminFestivals'
import type { FestivalDetail } from '../types'
import { CancelledSourceField } from './CancelledSourceField'

/**
 * Marks whole days of a festival as cancelled, each with its source. Marking a
 * day that is already marked replaces its source. A one-day festival has no day
 * to mark: when its day is off, the edition is, and the API refuses the day.
 */
export function CancelledDays({
  festival,
}: {
  festival: Pick<FestivalDetail, 'id' | 'start_date' | 'end_date' | 'cancelled_days'>
}) {
  const cancelMutation = useCancelFestivalDay()
  const restoreMutation = useRestoreFestivalDay()
  const [day, setDay] = useState('')
  const [source, setSource] = useState('')
  const [error, setError] = useState<string | null>(null)

  const cancelledDays = festival.cancelled_days ?? []
  if (festival.start_date === festival.end_date && cancelledDays.length === 0) {
    return null
  }

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault()
    setError(null)
    if (!day || !source.trim()) {
      setError('A cancelled day needs its date and the cancellation source')
      return
    }
    cancelMutation.mutate(
      { festivalId: festival.id, dayDate: day, sourceUrl: source.trim() },
      {
        onSuccess: () => {
          setDay('')
          setSource('')
        },
        onError: (err) =>
          setError(
            err instanceof Error ? err.message : 'Failed to mark the day cancelled'
          ),
      }
    )
  }

  const handleRestore = (dayDate: string) => {
    setError(null)
    restoreMutation.mutate(
      { festivalId: festival.id, dayDate },
      {
        onError: (err) =>
          setError(
            err instanceof Error
              ? err.message
              : 'Failed to remove the cancelled mark'
          ),
      }
    )
  }

  return (
    <form
      onSubmit={handleSubmit}
      noValidate
      aria-label="Cancelled days"
      className="space-y-3 rounded-lg border p-4"
    >
      <Label asChild className="text-sm font-medium">
        <h3>Cancelled Days</h3>
      </Label>
      {error && <InlineErrorBanner>{error}</InlineErrorBanner>}

      {cancelledDays.length > 0 && (
        <ul className="space-y-1">
          {cancelledDays.map(({ day_date, source_url }) => (
            <li key={day_date} className="flex items-center gap-3 text-sm">
              <span className="shrink-0 tabular-nums">{day_date}</span>
              <a
                href={source_url}
                target="_blank"
                rel={outboundRel()}
                className="min-w-0 flex-1 truncate text-link hover:underline"
              >
                {source_url}
              </a>
              <Button
                type="button"
                variant="ghost"
                size="sm"
                onClick={() => handleRestore(day_date)}
                disabled={restoreMutation.isPending}
                className="h-8 w-8 p-0 text-muted-foreground hover:text-destructive"
                aria-label={`Remove the cancelled mark of ${day_date}`}
              >
                <Trash2 className="h-3.5 w-3.5" />
              </Button>
            </li>
          ))}
        </ul>
      )}

      <div className="grid gap-3 sm:grid-cols-[10rem_1fr_auto] sm:items-end">
        <AdminFormField label="Day *" htmlFor="cancelled-day">
          <DateInput
            id="cancelled-day"
            value={day}
            min={festival.start_date}
            max={festival.end_date}
            onChange={(e) => setDay(e.target.value)}
          />
        </AdminFormField>
        <CancelledSourceField
          id="cancelled-day-source"
          value={source}
          onChange={setSource}
          required
        />
        <Button type="submit" variant="outline" disabled={cancelMutation.isPending}>
          {cancelMutation.isPending && (
            <Loader2 className="mr-2 h-4 w-4 animate-spin" />
          )}
          Mark Cancelled
        </Button>
      </div>
    </form>
  )
}
