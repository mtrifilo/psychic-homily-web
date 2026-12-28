import * as Sentry from '@sentry/nextjs'
import { scrubSensitiveHeaders } from './lib/sentry-scrub'
import { serverSentryEnvironment } from './lib/sentry-environment'

Sentry.init({
  dsn: process.env.NEXT_PUBLIC_SENTRY_DSN,

  // Names the deployment: production, stage, preview or development
  environment: serverSentryEnvironment(),

  // Adjust tracing sample rate for production
  // Disable tracing in development to reduce noise
  tracesSampleRate: process.env.NODE_ENV === 'production' ? 0.1 : 0,

  // Debug mode off - too verbose
  debug: false,

  // The edge SDK can attach request headers to transactions as root span
  // attributes, and to errors only if requestDataIntegration is added
  // (sendDefaultPii). beforeSend sees errors only, so both hooks are set.
  beforeSend: scrubSensitiveHeaders,
  beforeSendTransaction: scrubSensitiveHeaders,
})
