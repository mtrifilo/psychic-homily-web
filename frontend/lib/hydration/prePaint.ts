import { NAV_MODE_PRE_PAINT } from '@/lib/nav-mode'

/**
 * Each concern in its own function scope inside a try/catch:
 * `document.cookie` throws where cookies are blocked (a sandboxed frame), and
 * a concern that fails must leave its attribute unset, which is the default,
 * and let the others run.
 */
export function prePaintScript(concerns: readonly string[]): string {
  return concerns
    .map(concern => `(function(){try{${concern}}catch(e){}})();`)
    .join('')
}

/**
 * What this browser already knows, stamped on <html> before first paint.
 *
 * The server's HTML does not depend on anything a concern below reads (a
 * cookie this browser holds), so none of it can be in the HTML. Each concern
 * sets its own
 * attribute on <html>, which carries `suppressHydrationWarning`, and CSS
 * reads it. Nothing below <html> may differ by these attributes between the
 * server render and the first client render.
 *
 * A concern is a list of JavaScript statements owned by the module that owns
 * its attribute. A concern must interpolate only module-level constants and
 * must not contain "</script".
 */
export const PRE_PAINT_SCRIPT = prePaintScript([NAV_MODE_PRE_PAINT])
