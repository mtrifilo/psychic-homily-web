'use client'

import { Input } from '@/components/ui/input'
import { AdminFormField } from '@/components/admin/AdminFormLayout'

/** The page that says an act, a day or an edition was cancelled. */
export function CancelledSourceField({
  id,
  value,
  onChange,
  required,
}: {
  id: string
  value: string
  onChange: (value: string) => void
  required: boolean
}) {
  return (
    <AdminFormField
      label={required ? 'Cancellation Source *' : 'Cancellation Source'}
      htmlFor={id}
    >
      <Input
        id={id}
        type="url"
        value={value}
        onChange={(e) => onChange(e.target.value)}
        placeholder="https://..."
      />
    </AdminFormField>
  )
}
