package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
)

const (
	secretHeader     = "X-Relay-Secret"
	stageEnvironment = "stage"

	// Channel names as the log shows them.
	productionChannel = "production"
	stageChannel      = "stage"

	// maxBodyBytes is far above a deployment payload, whose only long value is
	// the commit message.
	maxBodyBytes = 1 << 20
)

// messageSender delivers one message to one channel, returning nil only when
// the channel has accepted it.
type messageSender interface {
	send(ctx context.Context, content string) error
}

// relay turns Railway webhook calls into Discord messages.
type relay struct {
	secretHash [sha256.Size]byte
	production messageSender
	stage      messageSender
	log        *slog.Logger
}

func newRelay(secret string, production, stage messageSender, log *slog.Logger) *relay {
	return &relay{
		secretHash: sha256.Sum256([]byte(secret)),
		production: production,
		stage:      stage,
		log:        log,
	}
}

// ServeHTTP matches paths itself because http.ServeMux answers an unclean path
// such as //railway with a redirect, and Railway counts a 3xx as delivered.
func (s *relay) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/health":
		s.serveHealth(w, r)
	case "/railway":
		s.serveRailway(w, r)
	default:
		s.logMisdirected(r)
		http.Error(w, "not found", http.StatusNotFound)
	}
}

func (s *relay) serveHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		refuseMethod(w, "GET, HEAD")
		return
	}
	_, _ = io.WriteString(w, "ok\n")
}

func (s *relay) serveRailway(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		s.logMisdirected(r)
		refuseMethod(w, http.MethodPost)
		return
	}
	if !s.authorized(r) {
		s.log.Error("alert refused: missing or wrong secret header")
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			s.log.Error("alert refused: body too large", "limit_bytes", maxBodyBytes)
			http.Error(w, "body too large", http.StatusRequestEntityTooLarge)
			return
		}
		s.log.Error("alert refused: body could not be read")
		http.Error(w, "body could not be read", http.StatusBadRequest)
		return
	}

	alert := s.readAlert(body)
	if err := alert.channel.send(r.Context(), alert.content); err != nil {
		if alert.channelName == stageChannel && isWebhookRefused(err) {
			// Railway pauses this URL, production alerts included, after too
			// many failures. A dead stage webhook would cause that, so its
			// alerts count as handled.
			s.log.Error("stage webhook refused: alert dropped", "event_type", alert.eventType, "reason", err.Error())
			_, _ = io.WriteString(w, "alert dropped: Discord refuses the stage webhook\n")
			return
		}
		s.log.Error("alert not delivered", "event_type", alert.eventType, "channel", alert.channelName, "reason", err.Error())
		// Any status outside 2xx and 3xx makes Railway retry.
		http.Error(w, "Discord did not accept the message", http.StatusBadGateway)
		return
	}
	s.log.Info("alert delivered", "event_type", alert.eventType, "channel", alert.channelName)
	w.WriteHeader(http.StatusNoContent)
}

func isWebhookRefused(err error) bool {
	var refused webhookRefusedError
	return errors.As(err, &refused)
}

// logMisdirected reports a request that knows the secret but has the wrong path
// or method, which means the webhook is set up wrong. Other such requests are
// internet noise.
func (s *relay) logMisdirected(r *http.Request) {
	if s.authorized(r) {
		s.log.Error("alert refused: wrong path or method")
	}
}

// authorized compares hashes, so neither the time nor the length check gives
// away anything about the secret.
func (s *relay) authorized(r *http.Request) bool {
	given := sha256.Sum256([]byte(r.Header.Get(secretHeader)))
	return subtle.ConstantTimeCompare(given[:], s.secretHash[:]) == 1
}

// routedAlert is a message with the channel it goes to.
type routedAlert struct {
	channel     messageSender
	channelName string
	eventType   string // safe to log
	content     string
}

// readAlert sends exactly the stage environment to the stage channel. Every
// other body, readable or not, goes to the production channel, so that no
// alert is lost silently.
func (s *relay) readAlert(body []byte) routedAlert {
	p, err := parsePayload(body)
	if err != nil {
		s.log.Warn("payload is not readable", "reason", err.Error(), "bytes", len(body))
		return routedAlert{s.production, productionChannel, "(unreadable)", renderUnreadable(body)}
	}

	eventType := p.loggableEventType()
	environment := p.environment()
	if environment == stageEnvironment {
		return routedAlert{s.stage, stageChannel, eventType, renderAlert(p)}
	}
	if strings.TrimSpace(environment) == "" {
		s.log.Warn("payload has no environment name", "event_type", eventType, "key_paths", p.keyPaths())
	}
	return routedAlert{s.production, productionChannel, eventType, renderAlert(p)}
}

func refuseMethod(w http.ResponseWriter, allowed string) {
	w.Header().Set("Allow", allowed)
	http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
}
