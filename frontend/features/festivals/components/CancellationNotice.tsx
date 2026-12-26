import { outboundRel } from '@/lib/outboundRel'
import type { CancellationNoticeText } from '../cancellations'

/**
 * The link to the page that says something was cancelled. `of` names what, for
 * a reader who meets several "Source" links out of context.
 */
export function CancellationSource({ url, of }: { url: string; of: string }) {
  if (!/^https?:\/\//i.test(url)) return null
  return (
    <a
      href={url}
      target="_blank"
      rel={outboundRel()}
      aria-label={`Source: ${of}`}
      className="text-link underline underline-offset-2"
    >
      Source
    </a>
  )
}

export function CancellationNotice({
  title,
  body,
  sourceUrl,
}: CancellationNoticeText) {
  return (
    <div
      data-testid="cancellation-notice"
      className="mt-3 rounded-md border border-border bg-card px-4 py-3 text-sm"
    >
      <p className="font-semibold">{title}</p>
      {(body || sourceUrl) && (
        <p className="mt-1 text-muted-foreground">
          {body}
          {body && sourceUrl && ' '}
          {sourceUrl && <CancellationSource url={sourceUrl} of={title} />}
        </p>
      )}
    </div>
  )
}
