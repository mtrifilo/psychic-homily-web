import * as Sentry from '@sentry/nextjs'
import { scrubSecretHeaders } from './lib/sentry-scrub'

Sentry.init({
  dsn: process.env.NEXT_PUBLIC_SENTRY_DSN,

  // Environment for filtering in Sentry dashboard
  environment: process.env.NODE_ENV,

  // Adjust tracing sample rate for production
  // Disable tracing in development to reduce noise
  tracesSampleRate: process.env.NODE_ENV === 'production' ? 0.1 : 0,

  // Debug mode off - too verbose
  debug: false,

  // The same scrub as the Node runtime, so an edge event that carries request
  // headers is held to the same list.
  beforeSend: scrubSecretHeaders,
  beforeSendTransaction: scrubSecretHeaders,
})
