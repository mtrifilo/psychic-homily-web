'use client'

import { useState } from 'react'
import { ChevronDown, ChevronRight, History, Loader2, RotateCcw } from 'lucide-react'
import { useEntityRevisions, useRollbackRevision } from '@/lib/hooks/common/useRevisions'
import type { RevisionItem, FieldChange, RollbackSkippedField } from '@/lib/hooks/common/useRevisions'
import { Button } from '@/components/ui/button'
import { Badge } from '@/components/ui/badge'
import { formatRelativeTime } from '@/lib/formatRelativeTime'
import { UserAttribution } from './UserAttribution'

interface RevisionHistoryProps {
  entityType: string
  entityId: string | number
  isAdmin?: boolean
}

/**
 * Format a value for display in revision diffs.
 */
function formatValue(value: unknown): string {
  if (value === null || value === undefined) return '(empty)'
  if (typeof value === 'string') return value || '(empty)'
  if (typeof value === 'boolean') return value ? 'true' : 'false'
  if (typeof value === 'number') return String(value)
  return JSON.stringify(value)
}

/**
 * Renders a single field change diff.
 */
function FieldChangeDiff({ change }: { change: FieldChange }) {
  return (
    <div className="py-1.5 text-sm">
      <span className="font-medium text-muted-foreground">{change.field}:</span>
      <div className="ml-4 mt-0.5 space-y-0.5">
        <div className="flex items-start gap-1.5">
          <span className="text-xs text-muted-foreground shrink-0 mt-0.5">-</span>
          <span className="text-red-400 line-through break-all">
            {formatValue(change.old_value)}
          </span>
        </div>
        <div className="flex items-start gap-1.5">
          <span className="text-xs text-muted-foreground shrink-0 mt-0.5">+</span>
          <span className="text-green-400 break-all">
            {formatValue(change.new_value)}
          </span>
        </div>
      </div>
    </div>
  )
}

/**
 * Fields a visitor never sees in the history, by entity type: the site does not
 * state publicly whether a label is active, so its history must not either.
 */
const ADMIN_ONLY_FIELDS: Readonly<Record<string, readonly string[]>> = {
  label: ['status'],
}

/** The changes this viewer may read. */
function visibleChanges(revision: RevisionItem, isAdmin: boolean): FieldChange[] {
  const hidden = isAdmin ? undefined : ADMIN_ONLY_FIELDS[revision.entity_type]
  return hidden
    ? revision.changes.filter(change => !hidden.includes(change.field))
    : revision.changes
}

/** No rollback has touched this row, shared so a render allocates nothing. */
const NO_SKIPPED_FIELDS: readonly RollbackSkippedField[] = []

/**
 * One row's view of the single rollback mutation every row shares.
 *
 * All three values are row-scoped together, because the mutation carries only
 * the LAST rollback: without the scoping, one row's skipped list renders under
 * every row, and every row's button spins while any one of them is rolling back.
 */
interface RowRollbackState {
  /** Fields the last rollback of THIS revision refused to restore. */
  skipped: readonly RollbackSkippedField[]
  /** Message from a rollback of THIS revision the server refused whole. */
  error: string | null
  /** Whether the rollback in flight is THIS row's. */
  isPending: boolean
}

/**
 * Reports what the rollback an admin just ran on THIS revision actually did.
 *
 * A rollback restores the fields that pass the server's write gates and refuses
 * the rest, so the refused list is the load-bearing part: without it the button
 * reads as a completed undo while part of the edit is still in place. The
 * failure case is here for the same reason, since a rollback the server refuses
 * outright otherwise leaves the panel unchanged and silent.
 *
 * The copy states what happened and does not reassure. A revision written before
 * the submit-time derivation can carry a previous value nobody vetted, and only
 * the URL and numeric fields have a gate, so "the other fields were restored" is
 * not by itself good news.
 */
function RollbackOutcome({ skipped, error }: RowRollbackState) {
  if (error) {
    return (
      <p className="mt-2 text-xs text-destructive" role="status">
        Rollback failed: {error}
      </p>
    )
  }
  if (skipped.length === 0) return null
  return (
    <div className="mt-2 text-xs" role="status">
      <p className="text-muted-foreground">
        Partial rollback. {skipped.length} field
        {skipped.length === 1 ? ' was' : 's were'} left unchanged:
      </p>
      <ul className="mt-1 space-y-0.5">
        {skipped.map(field => (
          <li key={field.field} className="text-destructive">
            <span className="font-medium">{field.field}</span>: {field.reason}
          </li>
        ))}
      </ul>
    </div>
  )
}

/**
 * Renders a single revision entry with expandable field changes.
 */
function RevisionEntry({
  revision,
  isAdmin,
  onRollback,
  rollback,
}: {
  revision: RevisionItem
  isAdmin: boolean
  onRollback: (revisionId: number) => void
  rollback: RowRollbackState
}) {
  const [expanded, setExpanded] = useState(false)
  const changes = visibleChanges(revision, isAdmin)

  return (
    <div className="border-b border-border/50 last:border-b-0">
      <button
        onClick={() => setExpanded(!expanded)}
        className="w-full flex items-start gap-3 py-3 px-2 text-left hover:bg-muted/30 transition-colors rounded-md"
      >
        <div className="mt-0.5 shrink-0 text-muted-foreground">
          {expanded ? (
            <ChevronDown className="h-4 w-4" />
          ) : (
            <ChevronRight className="h-4 w-4" />
          )}
        </div>
        <div className="flex-1 min-w-0">
          <div className="flex items-center gap-2 flex-wrap">
            {/* The byline is dropped entirely, not replaced with "Anonymous",
                when the backend will not name the author (hidden
                contributions, or an email-only name — PSY-1940). The row still
                carries its date, its summary and its field count, so the edit
                remains auditable; only the person goes unnamed. */}
            {revision.user_name && (
              /* Stop byline-link clicks from also toggling the surrounding
                 expand button (we're nested inside <button>; the link should
                 navigate, not collapse the row). */
              <span onClick={e => e.stopPropagation()}>
                <UserAttribution
                  name={revision.user_name}
                  username={revision.user_username}
                  className="text-sm font-medium text-foreground hover:underline"
                />
              </span>
            )}
            <span className="text-xs text-muted-foreground">
              {formatRelativeTime(revision.created_at)}
            </span>
          </div>
          {revision.summary && (
            <p className="text-sm text-muted-foreground mt-0.5 truncate">
              {revision.summary}
            </p>
          )}
          {/* A revision with nothing this viewer may read keeps its row, so the
              edit stays on record, and claims no count. */}
          {changes.length > 0 && (
            <p className="text-xs text-muted-foreground mt-0.5">
              {changes.length} field{changes.length === 1 ? '' : 's'} changed
            </p>
          )}
        </div>
      </button>

      {expanded && (
        <div className="ml-9 pb-3 pr-2">
          {changes.length > 0 && (
            <div className="border-l-2 border-border pl-3">
              {changes.map((change, idx) => (
                <FieldChangeDiff key={idx} change={change} />
              ))}
            </div>
          )}

          {isAdmin && (
            <div className="mt-3">
              <Button
                variant="outline"
                size="sm"
                onClick={() => {
                  if (
                    window.confirm(
                      `Are you sure you want to rollback revision #${revision.id}? This will revert the ${revision.changes.length} field change(s) to their previous values.`
                    )
                  ) {
                    onRollback(revision.id)
                  }
                }}
                disabled={rollback.isPending}
                className="text-xs"
              >
                {rollback.isPending ? (
                  <Loader2 className="h-3 w-3 mr-1.5 animate-spin" />
                ) : (
                  <RotateCcw className="h-3 w-3 mr-1.5" />
                )}
                Rollback
              </Button>
              <RollbackOutcome {...rollback} />
            </div>
          )}
        </div>
      )}
    </div>
  )
}

/**
 * Reduces the single rollback mutation every row shares to the ONE row it
 * belongs to, matching on the revision id it was called with (`variables`).
 */
function rollbackStateFor(
  revisionId: number,
  rollback: ReturnType<typeof useRollbackRevision>
): RowRollbackState {
  if (rollback.variables !== revisionId) {
    return { skipped: NO_SKIPPED_FIELDS, error: null, isPending: false }
  }
  return {
    skipped: rollback.data?.skipped_fields ?? NO_SKIPPED_FIELDS,
    error: rollback.isError ? ((rollback.error as Error)?.message || 'Unknown error') : null,
    isPending: rollback.isPending,
  }
}

/**
 * A collapsible section that displays revision history for any entity.
 * Shows field-level diffs and admin rollback controls.
 */
export function RevisionHistory({ entityType, entityId, isAdmin = false }: RevisionHistoryProps) {
  const [isOpen, setIsOpen] = useState(false)
  const [limit] = useState(20)
  const [offset, setOffset] = useState(0)

  const { data, isLoading, error } = useEntityRevisions(entityType, entityId, {
    enabled: isOpen,
    limit,
    offset,
  })

  // The entity type is handed to the hook so a successful rollback refreshes the
  // page around this panel, not just the panel. See useRollbackRevision.
  const rollback = useRollbackRevision(entityType)

  const total = data?.total ?? 0
  const revisions = data?.revisions ?? []
  const hasMore = offset + limit < total

  return (
    <div className="mt-8 border border-border/50 rounded-md">
      <button
        onClick={() => setIsOpen(!isOpen)}
        className="w-full flex items-center gap-2 px-4 py-3 text-left hover:bg-muted/30 transition-colors rounded-md"
      >
        <History className="h-4 w-4 text-muted-foreground shrink-0" />
        <span className="text-sm font-medium">History</span>
        {isOpen && total > 0 && (
          <Badge variant="secondary" className="text-xs px-1.5 py-0">
            {total}
          </Badge>
        )}
        <div className="flex-1" />
        {isOpen ? (
          <ChevronDown className="h-4 w-4 text-muted-foreground" />
        ) : (
          <ChevronRight className="h-4 w-4 text-muted-foreground" />
        )}
      </button>

      {isOpen && (
        <div className="px-4 pb-4">
          {isLoading && (
            <div className="flex justify-center py-6">
              <Loader2 className="h-5 w-5 animate-spin text-muted-foreground" />
            </div>
          )}

          {error && (
            <p className="text-sm text-destructive py-4">
              Failed to load revision history
            </p>
          )}

          {!isLoading && !error && revisions.length === 0 && (
            <p className="text-sm text-muted-foreground py-4">
              No edit history
            </p>
          )}

          {!isLoading && !error && revisions.length > 0 && (
            <>
              <div className="divide-y-0">
                {revisions.map(revision => (
                  <RevisionEntry
                    key={revision.id}
                    revision={revision}
                    isAdmin={isAdmin}
                    onRollback={id => rollback.mutate(id)}
                    rollback={rollbackStateFor(revision.id, rollback)}
                  />
                ))}
              </div>

              {hasMore && (
                <div className="mt-3 flex justify-center">
                  <Button
                    variant="outline"
                    size="sm"
                    onClick={() => setOffset(prev => prev + limit)}
                    className="text-xs"
                  >
                    Load more
                  </Button>
                </div>
              )}
            </>
          )}
        </div>
      )}
    </div>
  )
}
