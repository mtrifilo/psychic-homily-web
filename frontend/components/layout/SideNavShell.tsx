'use client'

import { useCallback } from 'react'
import { usePathname } from 'next/navigation'
import { Sidebar } from './Sidebar'
import { useLocalStorageEnum } from '@/lib/hooks/common/useLocalStorageEnum'

// Module-level `as const` tuple per useLocalStorageEnum's contract (stable
// `allowed` reference). Distinct key from the admin rail's
// `admin-sidebar-collapsed` so the two collapse states are independent.
const COLLAPSE_STATES = ['expanded', 'collapsed'] as const

// The row under the top bar: the global side rail to the left of the content
// column. AppShell renders it for every visitor in both nav layouts; the rail
// decides by CSS whether it displays (see Sidebar), and when it does not the
// content column has the whole row. Client-side because the rail's collapse
// state is local + browser persisted; `children` is the server-rendered page
// subtree passed through as a prop.
export function SideNavShell({ children }: { children: React.ReactNode }) {
  const pathname = usePathname()
  const [collapseState, setCollapseState] = useLocalStorageEnum(
    'sidebar-collapsed',
    'expanded',
    COLLAPSE_STATES
  )
  const collapsed = collapseState === 'collapsed'
  const toggleCollapse = useCallback(
    () => setCollapseState(collapsed ? 'expanded' : 'collapsed'),
    [collapsed, setCollapseState]
  )

  // The admin area renders its OWN always-on rail (AdminSidebar), so
  // the global public sidebar is left out under /admin; otherwise the side
  // layout would stack two left rails. usePathname() strips the ?tab= query,
  // so this still matches the /admin tab-shell and its sub-routes.
  const showGlobalSidebar = !pathname.startsWith('/admin')

  return (
    <div className="flex flex-1">
      {showGlobalSidebar && (
        <Sidebar collapsed={collapsed} onToggleCollapse={toggleCollapse} />
      )}
      <div className="flex min-w-0 flex-1 flex-col">{children}</div>
    </div>
  )
}
