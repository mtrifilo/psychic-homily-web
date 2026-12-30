import type { ReactNode } from 'react'
import { Check, Clock } from 'lucide-react'
import { cn } from '@/lib/utils'

const TONES = {
  pending: {
    box: 'border-pending-foreground bg-pending',
    text: 'text-pending-foreground',
    Icon: Clock,
  },
  success: {
    box: 'border-success-foreground bg-success',
    text: 'text-success-foreground',
    Icon: Check,
  },
} as const

/** A titled box in the delete-account dialog. `role` announces one that arrives. */
export function DeleteAccountNotice({
  tone,
  title,
  role,
  children,
}: {
  tone: keyof typeof TONES
  title: string
  role?: 'status' | 'alert'
  children: ReactNode
}) {
  const { box, text, Icon } = TONES[tone]
  return (
    <div role={role} className={cn('rounded-lg border p-4', box)}>
      <div className="flex items-start gap-2">
        <Icon aria-hidden className={cn('mt-0.5 h-4 w-4 shrink-0', text)} />
        <div className="space-y-1 text-sm">
          <p className={cn('font-semibold', text)}>{title}</p>
          <p className="text-muted-foreground">{children}</p>
        </div>
      </div>
    </div>
  )
}
