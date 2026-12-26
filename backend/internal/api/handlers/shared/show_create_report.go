package shared

import (
	"context"
	"errors"

	"github.com/getsentry/sentry-go"

	apperrors "psychic-homily-backend/internal/errors"
	"psychic-homily-backend/internal/logger"
	servicesshared "psychic-homily-backend/internal/services/shared"
)

// ReportShowCreateFailure sends a show create failure to Sentry with the request
// id, on the request's hub, or on a new hub when ctx carries none. Pass the
// service's own error, before any wrapping: a ShowError in the chain is a refusal
// the service already named, such as a duplicate or an unknown venue id, and is
// not reported.
//
// The fingerprint is the class of database failure. Every report comes from this
// one line, so the default grouping would put a new class of failure into the
// issue of an old one. The error text can name an artist or venue from the
// submission, never the submitter; the request body is redacted by
// observability.ScrubSentryEvent.
func ReportShowCreateFailure(ctx context.Context, err error) {
	var named *apperrors.ShowError
	if errors.As(err, &named) {
		return
	}
	hub := sentry.GetHubFromContext(ctx)
	if hub == nil {
		hub = sentry.NewHub(sentry.CurrentHub().Client(), sentry.NewScope())
	}
	class := servicesshared.DatabaseErrorClass(err)
	hub.WithScope(func(scope *sentry.Scope) {
		scope.SetTag("service", "show_create")
		scope.SetTag("error_code", apperrors.CodeShowCreateFailed)
		scope.SetTag("db_error", class)
		scope.SetTag("request_id", logger.GetRequestID(ctx))
		scope.SetFingerprint([]string{"show_create_failed", class})
		hub.CaptureException(err)
	})
}
