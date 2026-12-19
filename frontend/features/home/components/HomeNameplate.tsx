import { HomeDateline } from './HomeDateline'
import { HomeNameplateRig } from './HomeNameplateRig'

/**
 * The signed-in home's masthead, above the sections (Product Designs Home,
 * Concept 1 "Nameplate": phone 2241:3317, desktop 2242:3702).
 *
 * Below `sm` the top bar carries the wordmark (TopBar's `sm:hidden` mark is
 * the other half of this file's `sm` split; change them together), so this is
 * the short dateline alone. From `sm` it is the one-line wordmark at nameplate
 * size, scaled to the content column (100px tall from a 1429px viewport), as
 * the rig with its pause button (HomeNameplateRig), the long dateline centred
 * beneath, and a hairline. It scrolls with the page; it is not sticky. The
 * wordmark is decorative here: the page's h1 is the runtime's. Below `sm` the
 * rig's box is display:none, so a phone loads no rig code.
 *
 * Isomorphic: renders under the server's SignedInHome and under the client
 * fallback alike.
 */
export function HomeNameplate() {
  // pb: the board's gap down to the first section (20px under the phone
  // dateline, 32px under the hairline).
  //
  // The datelines arrive after hydration, so where a line can wrap its second
  // row is reserved up front and the arriving text cannot push the rendered
  // rows down. Measured in the data face with five-digit show and six-digit
  // entity counts: the short line is up to about 398px (wraps below a 430px
  // viewport, 12px padding + 2 x 16px rows), the long one up to about 631px
  // (wraps below about 670px, 2 x 18px rows).
  return (
    <div className="pb-5 sm:pb-8">
      <HomeDateline form="short" className="pt-3 max-[429px]:min-h-11 sm:hidden" />
      {/* pt-8 is the rig's strike origin too (HomeNameplateRig). */}
      <div className="hidden pt-8 sm:block">
        <HomeNameplateRig
          dateline={
            <HomeDateline
              form="long"
              className="mt-3.5 text-center max-[669px]:min-h-9"
            />
          }
        />
      </div>
    </div>
  )
}
