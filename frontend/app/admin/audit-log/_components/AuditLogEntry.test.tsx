import { describe, it, expect } from 'vitest'
import { render, screen } from '@testing-library/react'
import type { AuditLogEntry as AuditLogEntryType } from '@/lib/types/audit'
import { AuditLogEntry } from './AuditLogEntry'

describe('AuditLogEntry', () => {
  it.each([
    ['unpublish_show', 'show', 'Unpublished show', 'Show #42'],
    ['make_show_private', 'show', 'Made show private', 'Show #42'],
    ['publish_show', 'show', 'Published show', 'Show #42'],
    ['hide_comment', 'comment', 'Hid comment', 'comment #42'],
    ['restore_comment', 'comment', 'Restored comment', 'comment #42'],
    ['approve_comment', 'comment', 'Approved comment', 'comment #42'],
    ['reject_comment', 'comment', 'Rejected comment', 'comment #42'],
    ['moderate_comment_removal', 'comment', 'Removed comment', 'comment #42'],
    [
      'moderate_collection_visibility',
      'collection',
      'Changed collection visibility',
      'collection #42',
    ],
  ])('labels %s on a %s as "%s"', (action, entityType, label, entityLabel) => {
    const entry: AuditLogEntryType = {
      id: 1,
      actor_id: 6,
      action,
      entity_type: entityType,
      entity_id: 42,
      actor_email: 'admin@example.com',
      created_at: '2026-12-26T12:00:00Z',
      metadata: { old_status: 'approved', new_status: 'private' },
    }

    render(<AuditLogEntry entry={entry} />)

    expect(screen.getByText(label)).toBeInTheDocument()
    expect(screen.getByText(entityLabel)).toBeInTheDocument()
  })

  it.each([
    [false, 'Made collection private'],
    [true, 'Made collection public'],
  ])('says which way a collection went for is_public=%s', (isPublic, label) => {
    const entry: AuditLogEntryType = {
      id: 1,
      actor_id: 6,
      action: 'moderate_collection_visibility',
      entity_type: 'collection',
      entity_id: 42,
      actor_email: 'admin@example.com',
      created_at: '2026-12-31T12:00:00Z',
      metadata: { is_public: isPublic },
    }

    render(<AuditLogEntry entry={entry} />)

    expect(screen.getByText(label)).toBeInTheDocument()
  })
})
