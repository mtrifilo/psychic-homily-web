import { describe, it, expect } from 'vitest'
import { render, screen } from '@testing-library/react'
import type { AuditLogEntry as AuditLogEntryType } from '@/lib/types/audit'
import { AuditLogEntry } from './AuditLogEntry'

describe('AuditLogEntry', () => {
  it.each([
    ['unpublish_show', 'Unpublished show'],
    ['make_show_private', 'Made show private'],
    ['publish_show', 'Published show'],
  ])('labels %s as "%s"', (action, label) => {
    const entry: AuditLogEntryType = {
      id: 1,
      actor_id: 6,
      action,
      entity_type: 'show',
      entity_id: 42,
      actor_email: 'admin@example.com',
      created_at: '2026-12-26T12:00:00Z',
      metadata: { old_status: 'approved', new_status: 'private' },
    }

    render(<AuditLogEntry entry={entry} />)

    expect(screen.getByText(label)).toBeInTheDocument()
    expect(screen.getByText('Show #42')).toBeInTheDocument()
  })

  it.each([
    ['hide_comment', 'comment', 'Hid comment'],
    ['restore_comment', 'comment', 'Restored comment'],
    ['moderate_collection_visibility', 'collection', 'Changed collection visibility'],
  ])('labels %s on a %s as "%s"', (action, entityType, label) => {
    const entry: AuditLogEntryType = {
      id: 1,
      actor_id: 6,
      action,
      entity_type: entityType,
      entity_id: 42,
      actor_email: 'admin@example.com',
      created_at: '2026-12-31T12:00:00Z',
    }

    render(<AuditLogEntry entry={entry} />)

    expect(screen.getByText(label)).toBeInTheDocument()
    expect(screen.getByText(`${entityType} #42`)).toBeInTheDocument()
  })
})
