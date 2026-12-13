import { PRE_PAINT_SCRIPT } from '@/lib/hydration/prePaint'

/**
 * Runs the pre-paint script.
 *
 * Must render in `<head>`: a parser-blocking inline script there finishes
 * before the body is parsed, so the attributes it sets are in place for the
 * first paint. A plain inline `<script>`, not `next/script`, for the reason
 * given in ClickReplayScript. The CSP in `next.config.ts` allows inline
 * scripts.
 *
 * See `lib/hydration/prePaint.ts` for what it sets and its guarantees.
 */
export function PrePaintScript() {
  return (
    <script
      id="ph-pre-paint"
      // The payload interpolates only module-level constants (a cookie name,
      // an attribute name and a mode literal). No user input reaches it.
      dangerouslySetInnerHTML={{ __html: PRE_PAINT_SCRIPT }}
    />
  )
}
