'use client'

import { useId } from 'react'
import { Lock, User } from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import {
  Card, CardContent, CardDescription, CardHeader, CardTitle,
} from '@/components/ui/card'
import { cn } from '@/lib/utils'
import { TabLabel, tabBodyClassName } from '@/components/layout/nav/BottomTabBar'
import { BROWSE_LABEL, BrowseIcon } from '@/components/layout/nav/navData'
import {
  BROWSE_SHORTCUT_ID, barEditorAnchor, bottomBarHome, shortcutDestination,
} from '@/components/layout/nav/navShortcuts'
import {
  SETTINGS_ANCHOR_SCROLL_MT, useAnchorScroll,
} from '@/features/auth/components/settings/useAnchorScroll'
import { BarEditorFooter, MoveButton } from './barControls'
import { ShortcutList } from './ShortcutList'
import { bottomBarChoiceGroups } from './shortcutChoices'
import { useBarEditor } from './useBarEditor'

// A tab of the model is laid out as a tab of the bar is, and is no shorter
// than one (the bar's height less its top rule). It grows to the tallest tab
// beside it, so the arrows and locks under the tabs stay in one row.
const TAB_BOX_CLASS = cn(
  tabBodyClassName,
  'min-h-[calc(var(--bottom-tab-bar-height)-1px)] w-full grow'
)

/** What a tab shows for an id the bar holds: a page, or the Browse sheet. */
function tabOf(id: string): { label: string; icon: LucideIcon | undefined } {
  if (id === BROWSE_SHORTCUT_ID) return { label: BROWSE_LABEL, icon: BrowseIcon }
  const destination = shortcutDestination(id)
  return { label: destination?.label ?? id, icon: destination?.icon }
}

const tabLabel = (id: string) => tabOf(id).label

// The pages a tab can show never change while the app runs.
const CHOICE_GROUPS = bottomBarChoiceGroups()

/**
 * The phone bar's editor (Product Designs XakQQ0nYGqnt77PrHKO9IE, board
 * 2416:6411): a model of the bar whose three middle tabs are buttons. Home
 * and Account are drawn locked, because every bar starts and ends with them.
 *
 * Shown below `xl`, where the bottom bar is the bar in front of the person
 * and so its own live preview.
 */
export function BottomBarCard() {
  const anchor = barEditorAnchor('bottom_bar')
  const anchorRef = useAnchorScroll(anchor)
  const titleId = useId()
  const editor = useBarEditor('bottom_bar', tabLabel)

  return (
    <div className="xl:hidden">
      <Card
        ref={anchorRef}
        id={anchor}
        tabIndex={-1}
        className={cn(SETTINGS_ANCHOR_SCROLL_MT, 'focus:outline-none')}
      >
        <CardHeader>
          <CardTitle id={titleId} className="text-lg">
            Bottom bar
          </CardTitle>
          <CardDescription>
            Choose the three tabs between Home and Account. Saved to your account.
          </CardDescription>
        </CardHeader>
        {/* The model runs the card's full width, between two rules, as the bar
            runs the screen's. Home and Account take only the room they need,
            which leaves the label of each of the three tabs a real tab's width
            on a 390px phone, so a long name wraps here as it does on the bar. */}
        <div
          role="group"
          aria-labelledby={titleId}
          className="flex gap-1 border-y border-border px-1 py-3"
        >
          <FixedTab
            icon={bottomBarHome.icon}
            label={bottomBarHome.label}
            spokenName="Home, always first"
          />
          {editor.ids.map((id, index) => {
            const { label, icon: Icon } = tabOf(id)
            return (
              // Keyed by place, not by page: the button that opened the
              // list has to be the same element when the list closes.
              <div key={index} className="flex min-w-0 flex-1 flex-col items-center gap-1">
                <button
                  type="button"
                  {...editor.changeButton(index)}
                  className={cn(
                    TAB_BOX_CLASS,
                    'rounded-md border border-dashed border-muted-foreground/70 text-foreground transition-colors outline-none hover:bg-accent/50 focus-visible:ring-2 focus-visible:ring-ring/50 disabled:opacity-50'
                  )}
                >
                  {Icon && <Icon className="size-5" aria-hidden />}
                  <TabLabel>{label}</TabLabel>
                </button>
                <div className="flex">
                  <MoveButton {...editor.moveButton(index, 'left')} />
                  <MoveButton {...editor.moveButton(index, 'right')} />
                </div>
              </div>
            )
          })}
          <FixedTab icon={User} label="Account" spokenName="Account, always last" />
        </div>
        <CardContent className="space-y-4">
          <p className="text-sm text-muted-foreground">
            Tap a tab to change it. The arrows move it left or right.
          </p>
          <BarEditorFooter {...editor.footerProps} />
        </CardContent>
      </Card>
      <p className="mt-3 text-xs text-muted-foreground">
        Top bar links are set separately, on a screen 1280px or wider.
      </p>
      <ShortcutList
        surface="sheet"
        title="Choose a tab"
        groups={CHOICE_GROUPS}
        offersBrowse
        {...editor.listProps}
      />
    </div>
  )
}

// Home or Account: on every bar, in the same place, so it is drawn and named
// but is not a control. The lock stands where the other tabs have arrows.
function FixedTab({
  icon: Icon,
  label,
  spokenName,
}: {
  icon: LucideIcon | undefined
  label: string
  spokenName: string
}) {
  return (
    <div className="flex shrink-0 flex-col items-center gap-1 text-muted-foreground">
      {/* The side padding stands in for the width a tab has on the bar: a
          fixed tab here is only as wide as its name. */}
      <div className={cn(TAB_BOX_CLASS, 'px-0.5')}>
        {Icon && <Icon className="size-5" aria-hidden />}
        <span aria-hidden className="contents">
          <TabLabel>{label}</TabLabel>
        </span>
        <span className="sr-only">{spokenName}</span>
      </div>
      <div className="flex h-6 items-center">
        <Lock className="size-3.5" aria-hidden />
      </div>
    </div>
  )
}
