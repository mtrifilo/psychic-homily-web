import {
  forwardOneClickUnsubscribe,
  openUnsubscribePage,
} from '@/lib/unsubscribe-forward'

const PATH = '/unsubscribe/comment-subscription'

export function GET(request: Request): Response {
  return openUnsubscribePage(request, PATH)
}

export function POST(request: Request): Promise<Response> {
  return forwardOneClickUnsubscribe(request, PATH)
}
