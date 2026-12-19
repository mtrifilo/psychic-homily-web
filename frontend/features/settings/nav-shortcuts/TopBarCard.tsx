'use client'

import { useId } from 'react'
import { Plus } from 'lucide-react'
import {
  Card, CardContent, CardDescription, CardHeader, CardTitle,
} from '@/components/ui/card'
import { cn } from '@/lib/utils'
import { barEditorAnchor, shortcutDestination } from '@/components/layout/nav/navShortcuts'
import { useTopBarLinksClipped } from '@/components/layout/nav/topBarFit'
import {
  SETTINGS_ANCHOR_SCROLL_MT, useAnchorScroll,
} from '@/features/auth/components/settings/useAnchorScroll'
import { BarEditorFooter, MoveButton, RemoveButton } from './barControls'
import { ShortcutList } from './ShortcutList'
import { topBarChoiceGroups } from './shortcutChoices'
import { useBarEditor } from './useBarEditor'

const LINK_CHIP_CLASS =
  'inline-flex items-center gap-1.5 rounded-md border border-dashed border-muted-foreground/70 px-3 py-2 text-sm font-medium text-foreground transition-colors outline-none hover:bg-accent/50 focus-visible:ring-2 focus-visible:ring-ring/50 disabled:opacity-50'

const linkLabel = (id: string) => shortcutDestination(id)?.label ?? id

// The pages a link can be never change while the app runs.
const CHOICE_GROUPS = topBarChoiceGroups()

/**
 * The desktop bar's editor (Product Designs XakQQ0nYGqnt77PrHKO9IE, board
 * 2416:6411): the bar's links as a row of buttons, each with its arrows and
 * an x, and a last one that adds a link.
 *
 * Shown from `xl`, where the top bar is on screen. In the side layout the bar
 * shows no links, and the card says so: the list is still the person's, and
 * comes back with the top bar.
 */
export function TopBarCard({
  sideNavigation,
}: {
  /** Whether the side layout is the one on screen, so the bar shows no links. */
  sideNavigation: boolean
}) {
  const anchor = barEditorAnchor('top_bar')
  const anchorRef = useAnchorScroll(anchor)
  const titleId = useId()
  const editor = useBarEditor('top_bar', linkLabel)
  const linksClipped = useTopBarLinksClipped()

  return (
    <div className="hidden xl:block">
      <Card
        ref={anchorRef}
        id={anchor}
        tabIndex={-1}
        className={cn(SETTINGS_ANCHOR_SCROLL_MT, 'focus:outline-none')}
      >
        <CardHeader>
          <CardTitle id={titleId} className="text-lg">
            Top bar
          </CardTitle>
          <CardDescription>Choose up to six links. Saved to your account.</CardDescription>
        </CardHeader>
        <CardContent className="space-y-4">
          {sideNavigation && (
            <p className="text-sm text-muted-foreground">
              Side navigation is on, so these links are hidden for now.
            </p>
          )}
          <div
            role="group"
            aria-labelledby={titleId}
            className="flex flex-wrap items-start gap-x-3 gap-y-4"
          >
            {editor.ids.map((id, index) => (
              // Keyed by place, not by page: the button that opened the
              // list has to be the same element when the list closes.
              <div key={index} className="flex flex-col items-center gap-1">
                <button type="button" {...editor.changeButton(index)} className={LINK_CHIP_CLASS}>
                  {linkLabel(id)}
                </button>
                <div className="flex">
                  <MoveButton {...editor.moveButton(index, 'left')} />
                  <MoveButton {...editor.moveButton(index, 'right')} />
                  <RemoveButton {...editor.removeButton(index)} />
                </div>
              </div>
            ))}
            <button
              type="button"
              {...editor.addButton}
              className={cn(LINK_CHIP_CLASS, 'text-muted-foreground')}
            >
              <Plus className="size-4" aria-hidden />
              Add a link
            </button>
          </div>
          <p className="text-sm text-muted-foreground">
            Click a link to change it. The arrows move it left or right.
          </p>
          {editor.isFull && (
            <p className="text-xs text-muted-foreground">Six is the most the top bar holds.</p>
          )}
          {linksClipped && (
            <p className="text-sm text-muted-foreground">
              Some links do not fit this window and are left off the end.
            </p>
          )}
          <BarEditorFooter {...editor.footerProps} />
        </CardContent>
      </Card>
      <p className="mt-3 text-xs text-muted-foreground">
        Bottom bar tabs are set separately, on a phone or a narrower window.
      </p>
      <ShortcutList
        surface="dialog"
        title="Choose a link"
        groups={CHOICE_GROUPS}
        {...editor.listProps}
      />
    </div>
  )
}
