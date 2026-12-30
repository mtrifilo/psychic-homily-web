import {
  forwardOneClickUnsubscribe,
  openUnsubscribePage,
} from '@/lib/unsubscribe-forward'

type Context = { params: Promise<{ id: string }> }

async function apiPath({ params }: Context): Promise<string> {
  return `/unsubscribe/filter/${encodeURIComponent((await params).id)}`
}

export async function GET(request: Request, context: Context): Promise<Response> {
  return openUnsubscribePage(request, await apiPath(context))
}

export async function POST(request: Request, context: Context): Promise<Response> {
  return forwardOneClickUnsubscribe(request, await apiPath(context))
}
