package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode"

	"gorm.io/gorm"

	"psychic-homily-backend/internal/services/catalog"
	"psychic-homily-backend/internal/services/mbadapter"
	"psychic-homily-backend/internal/services/mbdump"
)

// runFromDump plans the links from an unpacked MusicBrainz download and, with
// --confirm, writes exactly the plan --expect-plan names, in one transaction.
//
// Beside where the links come from it differs from a run against MusicBrainz in
// this: a link a person made is not written at all, the artists' last answers
// are not recorded, and a plan that removes more than
// MBArtistLinkPlan.RemovalLimit is refused without --allow-many-removals.
//
// An artist whose id the download does not have blocks every removal of the
// run, as a "not found" from MusicBrainz does.
func runFromDump(ctx context.Context, database *gorm.DB, target string, opts options, w io.Writer) error {
	if err := opts.validate(); err != nil {
		return err
	}
	dump, err := mbdump.Open(opts.dumpDir)
	if err != nil {
		return err
	}
	identity, err := databaseIdentity(database)
	if err != nil {
		return err
	}
	target += ", " + identity
	mode := "DRY RUN"
	if opts.confirm {
		mode = "LIVE"
	}
	say(w, "=== Artist Member / Side-Project Edges from a MusicBrainz download (%s) ===\n", mode)
	say(w, "Target: %s\nDownload: %s, exported %s\n\n", target, opts.dumpDir, clean(dump.ExportedAt))

	err = catalog.NewArtistRelationshipService(database).ReviewMusicBrainzArtistLinks(ctx, catalog.MBArtistLinkReview{
		Load:  mbadapter.DumpArtistRelsLoader(dump),
		Apply: opts.confirm,
		Review: func(plan catalog.MBArtistLinkPlan) error {
			digest, err := planDigest(target, plan)
			if err != nil {
				return err
			}
			printPlan(w, plan, digest)
			tooMany := len(plan.Remove) > plan.RemovalLimit()
			if !opts.confirm {
				say(w, "DRY RUN: nothing was written. To apply exactly this plan, re-run with\n  --confirm --expect-plan %s", digest)
				if tooMany {
					say(w, " --allow-many-removals")
				}
				say(w, "\n")
				return nil
			}
			if digest != opts.expectPlan {
				return fmt.Errorf("the plan is now %s, not the reviewed %s", digest, opts.expectPlan)
			}
			if tooMany && !opts.allowManyRemovals {
				return fmt.Errorf("the plan removes %d of %d stored links, over the limit of %d; --allow-many-removals accepts that",
					len(plan.Remove), plan.StoredComputed, plan.RemovalLimit())
			}
			return nil
		},
	})
	switch {
	case errors.Is(err, catalog.ErrMBArtistLinksCommitUnknown):
		return fmt.Errorf("%w (a dry run shows which)", err)
	case err != nil && opts.confirm:
		return fmt.Errorf("not applied, nothing was written: %w", err)
	case err != nil:
		return err
	}
	if opts.confirm {
		say(w, "LIVE: committed.\n")
	}
	return nil
}

// planDigest names the writes of a plan against one database: the counts, then
// a hash of every link written or removed. A plan reviewed on one database
// cannot authorize writes on another.
func planDigest(target string, p catalog.MBArtistLinkPlan) (string, error) {
	doc, err := json.Marshal(struct {
		Target               string
		Add, Refresh, Remove []catalog.MBArtistLink
	}{target, p.Add, p.Refresh, p.Remove})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(doc)
	return fmt.Sprintf("add%d-refresh%d-remove%d-%s", len(p.Add), len(p.Refresh), len(p.Remove), hex.EncodeToString(sum[:8])), nil
}

func printPlan(w io.Writer, p catalog.MBArtistLinkPlan, digest string) {
	say(w, "Artists with a MusicBrainz id: %d\nStored computed links:         %d\n\n", p.ArtistsWithID, p.StoredComputed)
	printLinks(w, "Links to add", p.Add, true)
	printLinks(w, "Links to refresh: the stored evidence, score or source record is out of date", p.Refresh, true)
	printLinks(w, "Links to remove", p.Remove, false)
	if len(p.NotFound) > 0 {
		say(w, "Artists whose MusicBrainz id the download does not have: %d. While there are any, no link is removed.\n", len(p.NotFound))
		for _, a := range p.NotFound {
			say(w, "  artist %d  %s  %s\n", a.ID, clean(a.Name), clean(a.MusicBrainzArtistID))
		}
		say(w, "\n")
		printLinks(w, "Links the download does not give, kept for that reason", p.Held, false)
	}
	if len(p.Kept) > 0 {
		printLinks(w, "Links the download does not give, kept because a person or another source has them", p.Kept, false)
	}
	say(w, "Removals: %d, limit without --allow-many-removals: %d\nPlan digest: %s\n\n", len(p.Remove), p.RemovalLimit(), digest)
}

func printLinks(w io.Writer, title string, links []catalog.MBArtistLink, written bool) {
	say(w, "%s: %d\n", title, len(links))
	for _, l := range links {
		ended := ""
		if written && l.Ended {
			ended = "  (ended)"
		}
		say(w, "  %-12s  %s (%d) / %s (%d)%s\n", l.Type, clean(l.SourceArtistName), l.SourceArtistID, clean(l.TargetArtistName), l.TargetArtistID, ended)
	}
	say(w, "\n")
}

// databaseIdentity names the connected database as the server reports it, so a
// restored copy behind the same address counts as another database. The
// cluster's identifier is "unknown" to a role that may not read it.
func databaseIdentity(database *gorm.DB) (string, error) {
	var oid string
	if err := database.Raw(`SELECT oid::text FROM pg_database WHERE datname = current_database()`).Scan(&oid).Error; err != nil {
		return "", fmt.Errorf("read the database's oid: %w", err)
	}
	var cluster string
	if err := database.Raw(`SELECT system_identifier::text FROM pg_control_system()`).Scan(&cluster).Error; err != nil || cluster == "" {
		cluster = "unknown"
	}
	return fmt.Sprintf("oid %s, cluster %s", oid, cluster), nil
}

// clean drops characters that could rewrite or reorder the report a person
// reads before confirming.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || unicode.In(r, unicode.Zl, unicode.Zp) {
			return -1
		}
		return r
	}, s)
}

func say(w io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(w, format, args...)
}
