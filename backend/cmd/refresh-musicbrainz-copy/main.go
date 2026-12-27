// Command refresh-musicbrainz-copy keeps a local copy of the MusicBrainz
// database export for the commands that take --dump. It reads no database, no
// configuration and no secret.
//
// Usage:
//
//	go run ./cmd/refresh-musicbrainz-copy           # fetches a new copy when the newest is 14 days old
//	go run ./cmd/refresh-musicbrainz-copy --force   # fetches the newest export now, unless the copy is of it
//
// The copy is the directory named for its export, such as 20261216-002810, in
// the state folder; pass that directory to --dump. A run downloads about 8 GB
// and refuses to start with less than 35 GB free, what is already downloaded
// counted in. A run that failed or was stopped is repeated by running the
// command again, and the download goes on where it stopped.
//
// Publishing a copy deletes the one before it, so a report that is still
// reading that one fails; run it again on the new copy. Package mbcopy says
// how a run works.
//
// Exit status: 0 when the copy is new enough or was refreshed, 1 when the run
// failed, 3 when another run is going.
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"

	"psychic-homily-backend/internal/services/mbcopy"
)

func main() {
	dir := flag.String("state", "", "The state folder, an absolute path outside any git checkout, new or empty at first (default: psychic-homily-musicbrainz-copy in ~/Library/Application Support)")
	force := flag.Bool("force", false, "Fetch the newest export even when the copy is younger than 14 days")
	flag.Parse()
	if flag.NArg() > 0 {
		log.Fatalf("unexpected argument %q", flag.Arg(0))
	}
	if *dir == "" {
		var err error
		if *dir, err = mbcopy.DefaultDir(); err != nil {
			log.Fatal(err)
		}
	}
	signals := []os.Signal{os.Interrupt, syscall.SIGTERM}
	// Asking for a signal that nohup had turned off would turn it on again.
	if !signal.Ignored(syscall.SIGHUP) {
		signals = append(signals, syscall.SIGHUP)
	}
	ctx, stop := signal.NotifyContext(context.Background(), signals...)
	err := mbcopy.New(*dir, log.Printf).Refresh(ctx, *force)
	stop()
	switch {
	case errors.Is(err, mbcopy.ErrRunning):
		log.Print(err)
		os.Exit(3)
	case err != nil:
		log.Fatalf("FAILED: %v", err)
	}
}
