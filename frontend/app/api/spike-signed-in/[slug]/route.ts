import { NextRequest, NextResponse } from 'next/server'

/**
 * SPIKE PSY-2680 only, never merged. The destination of the cookie-keyed
 * rewrite in next.config.ts: proves which requests the rewrite claimed.
 */
export async function GET(
  request: NextRequest,
  { params }: { params: Promise<{ slug: string }> },
): Promise<NextResponse> {
  const { slug } = await params
  return NextResponse.json({
    rewrittenFor: slug,
    hasAuthCookie: request.cookies.has('auth_token'),
    at: new Date().toISOString(),
  })
}
