import { AppShell } from '@/components/layout/AppShell'
import Footer from '@/components/layout/Footer'
import { PostHogIdentify } from '@/components/layout/PostHogIdentify'

/**
 * The site's header, main landmark and footer around one page. Renders below
 * `<SessionProviders>`, whose auth context the header and the analytics
 * identity read.
 */
export function SiteFrame({ children }: { children: React.ReactNode }) {
  return (
    <>
      <PostHogIdentify />
      <AppShell>
        <main id="main-content" className="flex-1">{children}</main>
        <Footer />
      </AppShell>
    </>
  )
}
