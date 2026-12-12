import { NextRequest, NextResponse } from 'next/server'
import { revalidatePath, revalidateTag } from 'next/cache'

/**
 * SPIKE PSY-2680 only, never merged. Reached only through the deployment's
 * protection. Body: { "mode": "tag-max" | "tag-expire0" | "path", "slug": "..." }.
 */
const SLUG_PATTERN = /^[a-z0-9]+(?:-[a-z0-9]+)*$/

export async function POST(request: NextRequest): Promise<NextResponse> {
  const body = (await request.json()) as { mode?: string; slug?: string }
  const slug = body.slug ?? ''
  if (!SLUG_PATTERN.test(slug)) {
    return NextResponse.json({ error: 'bad slug' }, { status: 400 })
  }
  const tag = `release:${slug}`
  switch (body.mode) {
    case 'tag-max':
      revalidateTag(tag, 'max')
      break
    case 'tag-expire0':
      revalidateTag(tag, { expire: 0 })
      break
    case 'path':
      revalidatePath(`/releases/${slug}`)
      break
    default:
      return NextResponse.json({ error: 'bad mode' }, { status: 400 })
  }
  return NextResponse.json({ mode: body.mode, tag, at: new Date().toISOString() })
}
