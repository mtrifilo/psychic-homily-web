import { Suspense } from 'react'

// SPIKE PSY-2680: the boundary the root layout no longer holds.
export default function SpikeSuspenseLayout({ children }: { children: React.ReactNode }) {
  return <Suspense fallback={null}>{children}</Suspense>
}
