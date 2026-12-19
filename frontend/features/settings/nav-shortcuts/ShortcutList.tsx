'use client'

import { useId } from 'react'
import { Check } from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import {
  Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle,
} from '@/components/ui/dialog'
import {
  Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle,
} from '@/components/ui/sheet'
import { cn } from '@/lib/utils'
import {
  BROWSE_LABEL, BrowseIcon, navGroupLabelClassName,
} from '@/components/layout/nav/navData'
import { BROWSE_SHORTCUT_ID } from '@/components/layout/nav/navShortcuts'
import type { ShortcutChoiceGroup } from './shortcutChoices'

const SWAP_LINE = 'Picking one that is already on your bar swaps the two.'
const ON_BAR_TAG = 'On your bar'

interface ShortcutListProps {
  /** A sheet rising from the bottom on a phone, a dialog on a desktop. */
  surface: 'sheet' | 'dialog'
  open: boolean
  onClose: () => void
  title: string
  groups: ShortcutChoiceGroup[]
  /** The bottom bar's list leads with Browse, which is a tab but not a page. */
  offersBrowse?: boolean
  /** What the bar holds now, by id. */
  barIds: readonly string[]
  /** What the slot being changed holds, or null when the list is adding a link. */
  currentId: string | null
  onChoose: (id: string) => void
  onCloseAutoFocus: (event: Event) => void
}

/**
 * The pages a tab or link can be, grouped as the Browse sheet groups them.
 *
 * Changing a slot offers everything: the slot's own page is marked, and a
 * page elsewhere on the bar is tagged and trades places with it. Adding a
 * link has nothing to trade, so a page already on the bar cannot be picked.
 */
export function ShortcutList({
  surface,
  open,
  onClose,
  title,
  groups,
  offersBrowse = false,
  barIds,
  currentId,
  onChoose,
  onCloseAutoFocus,
}: ShortcutListProps) {
  const adding = currentId === null
  const onOpenChange = (next: boolean) => {
    if (!next) onClose()
  }
  const row = (id: string, label: string, icon: LucideIcon | undefined, hint?: string) => (
    <ChoiceRow
      key={id}
      label={label}
      icon={icon}
      hint={hint}
      current={id === currentId}
      onBar={barIds.includes(id)}
      adding={adding}
      onChoose={() => onChoose(id)}
    />
  )
  const body = (
    <>
      {currentId === BROWSE_SHORTCUT_ID && (
        <p className="mb-2 bg-muted px-3 py-2.5 text-sm text-foreground">
          Browse stays one tap away in your Account tab.
        </p>
      )}
      {offersBrowse && (
        <div className="mb-4">{row(BROWSE_SHORTCUT_ID, BROWSE_LABEL, BrowseIcon, 'All pages')}</div>
      )}
      <div className={cn(surface === 'dialog' && 'grid grid-cols-3 gap-x-6')}>
        {groups.map(group => (
          <ChoiceGroup key={group.label} label={group.label}>
            {group.choices.map(choice =>
              row(choice.id, choice.destination.label, choice.destination.icon)
            )}
          </ChoiceGroup>
        ))}
      </div>
    </>
  )

  if (surface === 'sheet') {
    return (
      <Sheet open={open} onOpenChange={onOpenChange}>
        <SheetContent
          side="bottom"
          onCloseAutoFocus={onCloseAutoFocus}
          // With no line under the title there is nothing to describe it by.
          {...(adding && { 'aria-describedby': undefined })}
          className="max-h-[80dvh] gap-0 pl-[env(safe-area-inset-left)] pr-[env(safe-area-inset-right)]"
        >
          <SheetHeader className="border-b border-border/50 px-4 py-3">
            <SheetTitle className="text-left text-base">{title}</SheetTitle>
            {!adding && <SheetDescription>{SWAP_LINE}</SheetDescription>}
          </SheetHeader>
          <div className="overflow-y-auto px-2 py-4">{body}</div>
        </SheetContent>
      </Sheet>
    )
  }
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        onCloseAutoFocus={onCloseAutoFocus}
        {...(adding && { 'aria-describedby': undefined })}
        className="max-h-[85dvh] max-w-3xl overflow-y-auto"
      >
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          {!adding && <DialogDescription>{SWAP_LINE}</DialogDescription>}
        </DialogHeader>
        <div>{body}</div>
      </DialogContent>
    </Dialog>
  )
}

function ChoiceGroup({ label, children }: { label: string; children: React.ReactNode }) {
  const labelId = useId()
  return (
    <div role="group" aria-labelledby={labelId} className="mb-4">
      <p id={labelId} className={cn('mb-2 px-3', navGroupLabelClassName)}>
        {label}
      </p>
      {children}
    </div>
  )
}

function ChoiceRow({
  label,
  icon: Icon,
  hint,
  current,
  onBar,
  adding,
  onChoose,
}: {
  label: string
  icon: LucideIcon | undefined
  hint?: string
  current: boolean
  onBar: boolean
  adding: boolean
  onChoose: () => void
}) {
  const tag = onBar && !current ? ON_BAR_TAG : undefined
  return (
    <button
      type="button"
      onClick={onChoose}
      disabled={adding && onBar}
      aria-current={current ? 'true' : undefined}
      // The row's parts sit side by side with no text between them, so read
      // from its content the name would run them together.
      aria-label={[label, hint, tag].filter(Boolean).join(', ')}
      className="flex w-full items-center gap-3 rounded-md px-3 py-2.5 text-left text-sm font-medium text-foreground transition-colors hover:bg-accent/50 hover:text-accent-foreground disabled:pointer-events-none disabled:opacity-50"
    >
      {Icon && <Icon className="size-4 shrink-0" aria-hidden />}
      <span>{label}</span>
      {hint && <span className="text-xs font-normal text-muted-foreground">{hint}</span>}
      {current && <Check className="ml-auto size-4 shrink-0 text-primary" aria-hidden />}
      {tag && (
        <span className="ml-auto shrink-0 text-xs font-normal text-muted-foreground">{tag}</span>
      )}
    </button>
  )
}
