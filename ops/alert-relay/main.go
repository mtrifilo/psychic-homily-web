// Command alert-relay receives Railway's project webhook and posts each alert
// to the Discord channel of the environment it came from.
package main

import (
	"log/slog"
	"net/http"
	"os"
	"time"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		log.Error("refusing to start", "reason", err.Error())
		os.Exit(1)
	}

	server := newServer(cfg.port, newRelayFromConfig(cfg, newDiscordClient(), log))

	log.Info("listening", "port", cfg.port)
	if err := server.ListenAndServe(); err != nil {
		log.Error("server stopped", "reason", err.Error())
		os.Exit(1)
	}
}

func newRelayFromConfig(cfg config, client *http.Client, log *slog.Logger) *relay {
	return newRelay(
		cfg.relaySecret,
		newDiscordWebhook(cfg.productionWebhook, client),
		newDiscordWebhook(cfg.stageWebhook, client),
		log,
	)
}

// newServer bounds a slow caller. Reading a request and calling Discord
// together stay well inside the 30 seconds Railway waits, and WriteTimeout,
// which also covers reading the body, leaves room for both.
func newServer(port string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              ":" + port,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      20 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
}
